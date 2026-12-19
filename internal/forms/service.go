package forms

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/netx"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

//go:embed helper.js
var helperJS []byte

// Public limits from P12 §3.
const (
	maxBodyBytes          = 16 << 10
	maxRequestsAll        = 32
	maxRequestsPerSite    = 4
	maxAddressBurst       = 20
	addressRefill         = 10 * time.Second
	maxSiteBurst          = 60
	siteRefill            = time.Second
	maxMessageBurst       = 3
	messageRefill         = 5 * time.Minute
	maxMessagesPerDay     = 10
	maxTrapsAddressCap    = 50000
	tooFastWindow         = 2 * time.Second
	maxLinks              = 3
	siteDailyQuarantine   = 50
	quarantineFillPerHour = 20
)

// Message is one stored form submission.
type Message struct {
	ID         int64
	SiteID     string
	ReceivedAt int64
	State      string
	Reason     string
	Page       string
	FieldsEnc  []byte
	Size       int64
	IPHash     string
	Attempts   int
	NextAt     int64
	SentAt     *int64
	LastError  string
	TextHash   string
}

// Fields returns the decrypted form fields of a stored message.
func (s *Service) Fields(m Message) ([]Field, error) {
	return s.decryptFields(m.SiteID, m.FieldsEnc)
}

// SiteInfo is one site's form configuration as the listener needs it.
type SiteInfo struct {
	ID           string
	Name         string
	OwnerEmail   string
	State        string
	Generation   int64
	FormsEnabled bool
	Settings     Settings
	PublicLang   string
}

// TurnstileAnswer is Cloudflare's siteverify response fields we need.
type TurnstileAnswer struct {
	Success  bool
	Hostname string
}

// TurnstileVerifier checks a Turnstile response. Tests replace it through Options.
type TurnstileVerifier func(ctx context.Context, secret, response, remoteIP string) (TurnstileAnswer, error)

// Options configures the forms service.
type Options struct {
	Store           *Store
	Main            *db.DB
	MasterKey       []byte
	Cats            i18n.Catalogs
	Log             *slog.Logger
	Now             func() time.Time
	Loc             *time.Location
	Proxies         netx.Proxies
	ContentDir      string
	Secrets         *secrets.Box
	Mailer          *mail.Service
	OnTrial         func() bool
	VerifyTurnstile TurnstileVerifier
	TurnstileURL    string
}

// Service owns forms storage, the public listener, delivery and panel operations.
type Service struct {
	store      *Store
	main       *db.DB
	fieldsKey  []byte
	tokenKey   []byte
	ipKey      []byte
	cats       i18n.Catalogs
	log        *slog.Logger
	now        func() time.Time
	loc        *time.Location
	proxies    netx.Proxies
	contentDir string
	secrets    *secrets.Box
	mailer     *mail.Service
	onTrial    func() bool
	startedAt  int64

	tokens       *tokenReplay
	requestAddr  *tokenBuckets
	requestSite  *tokenBuckets
	messageAddr  *tokenBuckets
	conc         *concurrency
	turnstile    TurnstileVerifier
	turnstileURL string
	turnstileCli *http.Client

	helperETag string

	manifestMu    sync.Mutex
	manifestCache *manifest.Manifest
	manifestMod   time.Time
	manifestSize  int64
}

// NewService builds the forms service and derives its purpose keys.
func NewService(opts Options) (*Service, error) {
	if opts.Store == nil || opts.Main == nil {
		return nil, errors.New("forms: store and main database are required")
	}
	if len(opts.MasterKey) == 0 {
		return nil, errors.New("forms: master key is required")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	loc := opts.Loc
	if loc == nil {
		loc = time.UTC
	}
	cats := opts.Cats
	if cats == nil {
		var err error
		if cats, err = i18n.Load(); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(helperJS)
	s := &Service{
		store: opts.Store, main: opts.Main,
		fieldsKey: secrets.Derive(opts.MasterKey, "forms-fields"),
		tokenKey:  secrets.Derive(opts.MasterKey, "forms-token"),
		ipKey:     secrets.Derive(opts.MasterKey, "forms-ip"),
		cats:      cats, log: opts.Log, now: now, loc: loc, proxies: opts.Proxies,
		contentDir: opts.ContentDir, secrets: opts.Secrets, mailer: opts.Mailer,
		onTrial: opts.OnTrial, startedAt: now().UnixMilli(),
		tokens:       &tokenReplay{used: map[string]int64{}},
		conc:         newConcurrency(maxRequestsAll, maxRequestsPerSite),
		helperETag:   `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`,
		turnstileURL: opts.TurnstileURL,
	}
	clock := func() time.Time { return s.now() }
	s.requestAddr = newTokenBuckets(maxAddressBurst, addressRefill, maxTrapsAddressCap, clock)
	s.requestSite = newTokenBuckets(maxSiteBurst, siteRefill, 10000, clock)
	s.messageAddr = newTokenBuckets(maxMessageBurst, messageRefill, maxTrapsAddressCap, clock)
	if s.log == nil {
		s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if s.turnstileURL == "" {
		s.turnstileURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"
	}
	s.turnstileCli = &http.Client{Timeout: 5 * time.Second}
	s.turnstile = opts.VerifyTurnstile
	if s.turnstile == nil {
		s.turnstile = s.defaultTurnstileVerify
	}
	return s, nil
}

// Store returns the underlying forms database.
func (s *Service) Store() *Store { return s.store }

// TurnstileSecretName is the encrypted secret name for a site's Turnstile key.
func TurnstileSecretName(site string) string { return "forms.turnstile." + site }

func (s *Service) turnstileSecret(ctx context.Context, site string) (string, error) {
	if s.secrets == nil {
		return "", secrets.ErrNotFound
	}
	return s.secrets.Get(ctx, TurnstileSecretName(site))
}

// Now returns the service clock (used by jobs and tests).
func (s *Service) Now() time.Time { return s.now() }

func (s *Service) defaultTurnstileVerify(ctx context.Context, secret, response, remoteIP string) (TurnstileAnswer, error) {
	form := "secret=" + urlQueryEscape(secret) + "&response=" + urlQueryEscape(response)
	if remoteIP != "" {
		form += "&remoteip=" + urlQueryEscape(remoteIP)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.turnstileURL, strings.NewReader(form))
	if err != nil {
		return TurnstileAnswer{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := s.turnstileCli.Do(req)
	if err != nil {
		return TurnstileAnswer{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if err != nil {
		return TurnstileAnswer{}, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return TurnstileAnswer{}, fmt.Errorf("turnstile: HTTP %d", res.StatusCode)
	}
	var parsed struct {
		Success  bool   `json:"success"`
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return TurnstileAnswer{}, err
	}
	return TurnstileAnswer{Success: parsed.Success, Hostname: parsed.Hostname}, nil
}

func urlQueryEscape(s string) string { return url.QueryEscape(s) }

func normalizeHost(hostport string) (string, bool) {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host, manifest.ValidHost(host)
}

// loadManifest reads the publication manifest, caching it while the file is unchanged.
func (s *Service) loadManifest() (*manifest.Manifest, error) {
	path := filepath.Join(s.contentDir, manifest.FileName)
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	s.manifestMu.Lock()
	defer s.manifestMu.Unlock()
	if s.manifestCache != nil && info.ModTime().Equal(s.manifestMod) && info.Size() == s.manifestSize {
		return s.manifestCache, nil
	}
	m, err := manifest.Read(path)
	if err != nil {
		return nil, err
	}
	s.manifestCache, s.manifestMod, s.manifestSize = m, info.ModTime(), info.Size()
	return m, nil
}

// HostFor returns the site ID the manifest maps host to, or "" when it is not a host of an
// active site.
func (s *Service) HostFor(host string) (string, bool) {
	host, ok := normalizeHost(host)
	if !ok {
		return "", false
	}
	m, err := s.loadManifest()
	if err != nil {
		return "", false
	}
	h, ok := m.Hosts[host]
	if !ok {
		return "", false
	}
	st, ok := m.Sites[h.Site]
	if !ok || st.State != manifest.StateActive {
		return "", false
	}
	return h.Site, true
}

// hostBelongsToSite reports whether origin is a host of this site (for Origin checking).
func (s *Service) hostBelongsToSite(host, siteID string) bool {
	host, ok := normalizeHost(host)
	if !ok {
		return false
	}
	m, err := s.loadManifest()
	if err != nil {
		return false
	}
	h, ok := m.Hosts[host]
	return ok && h.Site == siteID
}

// SiteByID reads one site's form configuration from the panel database.
func (s *Service) SiteByID(ctx context.Context, id string) (SiteInfo, error) {
	var si SiteInfo
	var enabled int
	var raw sql.NullString
	err := s.main.R.QueryRowContext(ctx, `SELECT id, name, state, current_generation, owner_email, forms_enabled, forms_settings
		FROM sites WHERE id = ? AND deleted_at IS NULL`, id).Scan(&si.ID, &si.Name, &si.State, &si.Generation, &si.OwnerEmail, &enabled, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return SiteInfo{}, refusal("site.not_found")
	}
	if err != nil {
		return SiteInfo{}, err
	}
	si.FormsEnabled = enabled != 0
	if raw.Valid {
		si.Settings, err = ParseSettings(json.RawMessage(raw.String))
		if err != nil {
			return SiteInfo{}, err
		}
	} else {
		si.Settings = DefaultSettings()
	}
	return si, nil
}

// lookupSite resolves a request host to an active site with forms on.
func (s *Service) lookupSite(ctx context.Context, hostport string) (SiteInfo, bool) {
	siteID, ok := s.HostFor(hostport)
	if !ok {
		return SiteInfo{}, false
	}
	si, err := s.SiteByID(ctx, siteID)
	if err != nil || !si.FormsEnabled || si.State != manifest.StateActive || si.Generation <= 0 {
		return SiteInfo{}, false
	}
	if m, err := s.loadManifest(); err == nil {
		si.PublicLang = m.PublicLang
	}
	return si, true
}

// isDeleted reports whether site has been deleted from the panel database.
func (s *Service) isDeleted(ctx context.Context, id string) bool {
	var deleted sql.NullInt64
	err := s.main.R.QueryRowContext(ctx, `SELECT deleted_at FROM sites WHERE id = ?`, id).Scan(&deleted)
	return err != nil || deleted.Valid
}

func (s *Service) encryptFields(site string, fields []Field) ([]byte, int, error) {
	raw, err := json.Marshal(fields)
	if err != nil {
		return nil, 0, err
	}
	aead, err := chacha20poly1305.NewX(s.fieldsKey)
	if err != nil {
		return nil, 0, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, 0, err
	}
	out := aead.Seal(nonce, nonce, raw, []byte(site))
	return out, len(raw), nil
}

func (s *Service) decryptFields(site string, enc []byte) ([]Field, error) {
	if len(enc) == 0 {
		return []Field{}, nil
	}
	aead, err := chacha20poly1305.NewX(s.fieldsKey)
	if err != nil {
		return nil, err
	}
	if len(enc) < aead.NonceSize() {
		return nil, errors.New("forms: encrypted fields are truncated")
	}
	raw, err := aead.Open(nil, enc[:aead.NonceSize()], enc[aead.NonceSize():], []byte(site))
	if err != nil {
		return nil, err
	}
	var fields []Field
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		fields = []Field{}
	}
	return fields, nil
}

func (s *Service) ipHashFor(ip netip.Addr) string {
	return s.ipHash(ip, s.now())
}

// fieldText returns the concatenated values used for duplicate detection and link counting.
func fieldText(fields []Field) string {
	var b strings.Builder
	for i, f := range fields {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(f.Value)
	}
	return b.String()
}
