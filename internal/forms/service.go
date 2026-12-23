package forms

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/formhelper"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/mail"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/netx"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Limits from P12 §3 and the security review decisions.
const (
	maxBodyBytes          = 16 << 10
	bodySlotsAll          = 200
	bodySlotsAddr         = 3
	bodySlotsSite         = 40
	bodySlotsSubnet       = 40
	bodyReadTimeout       = 4 * time.Second
	maxSubnetBurst        = 30
	subnetRefill          = 2 * time.Second
	maxMessageSubnetBurst = 10
	messageSubnetRefill   = 5 * time.Minute
	maxRequestsAll        = 32
	maxRequestsPerSite    = 4
	maxAddressBurst       = 6
	addressRefill         = time.Minute
	maxSiteBurst          = 120
	siteRefill            = 50 * time.Millisecond
	maxStaticBurst        = 30
	staticRefill          = 2 * time.Second
	maxMessageBurst       = 3
	messageRefill         = 5 * time.Minute
	maxMessagesPerDay     = 10
	maxAddressCap         = 50000
	tooFastWindow         = 2 * time.Second
	maxLinks              = 3
	siteDailyQuarantine   = 50
	quarantineFillPerHour = 20
	siteCacheTTL          = 2 * time.Second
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
	Domains      int
	FormsEnabled bool
	Settings     Settings
	PublicLang   string
}

// TurnstileAnswer is Cloudflare's siteverify response fields we need.
type TurnstileAnswer struct {
	Success    bool
	Hostname   string
	ErrorCodes []string
}

// SecretInvalid reports whether Cloudflare refused the widget's secret itself rather than the
// visitor's response.
func (a TurnstileAnswer) SecretInvalid() bool {
	for _, c := range a.ErrorCodes {
		if c == "invalid-input-secret" || c == "missing-input-secret" {
			return true
		}
	}
	return false
}

// Failed reports that Cloudflare could not check anything; the visitor is not to blame.
func (a TurnstileAnswer) Failed() bool {
	return slices.Contains(a.ErrorCodes, "internal-error")
}

// Configuration problems stored for the panel's warning.
const (
	TurnstileProblemMissingSecret = "missing_secret"
	TurnstileProblemInvalidSecret = "invalid_secret"
	TurnstileProblemUnreachable   = "unreachable"
	TurnstileProblemDomains       = "domains" // the shared widget does not know all domains of the site
)

// TurnstileVerifier checks a Turnstile response. Tests replace it through Options.
type TurnstileVerifier func(ctx context.Context, secret, response string) (TurnstileAnswer, error)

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
	Helper          []byte
	// Unavailable, when set with a nil Store, makes the listener answer 503 while the rest
	// of the control plane keeps working (for example a forms.db newer than this build).
	Unavailable error
}

type siteCacheEntry struct {
	info SiteInfo
	at   time.Time
}

// Service owns forms storage, the public listener, delivery and panel operations.
type Service struct {
	store      *Store
	main       *db.DB
	fieldsKey  []byte
	tokenKey   []byte
	textKey    []byte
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

	unavailableMu  sync.RWMutex
	unavailableErr error

	siteCacheMu sync.Mutex
	siteCache   map[string]siteCacheEntry

	saltMu  sync.Mutex
	saltDay string
	salt    []byte

	tokens          *tokenReplay
	requestAddr     *tokenBuckets
	requestSubnet   *tokenBuckets
	requestSite     *tokenBuckets
	staticAddr      *tokenBuckets
	messageAddr     *tokenBuckets
	messageSubnet   *tokenBuckets
	bodySlots       *addrSlots
	siteBodySlots   *addrSlots
	subnetBodySlots *addrSlots
	bodyReads       atomic.Int64
	conc            *concurrency
	turnstile       TurnstileVerifier
	turnstileURL    string
	turnstileCli    *http.Client
	issueMu         sync.Mutex
	turnstileIssues map[string]string

	helper     []byte
	helperETag string

	deliverWake   chan struct{}
	deliverMu     sync.Mutex
	stopped       bool // under deliverMu
	siteMailMu    sync.Mutex
	siteMailState map[string]*siteMailBucket

	manifestMu    sync.Mutex
	manifestCache *manifest.Manifest
	manifestMod   time.Time
	manifestSize  int64
}

// NewService builds the forms service and derives its purpose keys.
func NewService(opts Options) (*Service, error) {
	if opts.Main == nil {
		return nil, errors.New("forms: main database is required")
	}
	if opts.Store == nil && opts.Unavailable == nil {
		return nil, errors.New("forms: store is required")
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
	helper := opts.Helper
	if helper == nil {
		var herr error
		helper, herr = formhelper.Script()
		if herr != nil {
			if opts.Unavailable == nil {
				opts.Unavailable = herr
			}
			helper = nil
		}
	}
	sum := sha256.Sum256(helper)
	s := &Service{
		store: opts.Store, main: opts.Main,
		fieldsKey: secrets.Derive(opts.MasterKey, "forms-fields"),
		tokenKey:  secrets.Derive(opts.MasterKey, "forms-token"),
		textKey:   secrets.Derive(opts.MasterKey, "forms-text"),
		cats:      cats, log: opts.Log, now: now, loc: loc, proxies: opts.Proxies,
		contentDir: opts.ContentDir, secrets: opts.Secrets, mailer: opts.Mailer,
		onTrial: opts.OnTrial, startedAt: now().UnixMilli(),
		unavailableErr:  opts.Unavailable,
		siteCache:       map[string]siteCacheEntry{},
		tokens:          &tokenReplay{used: map[string]int64{}},
		conc:            newConcurrency(maxRequestsAll, maxRequestsPerSite),
		bodySlots:       newAddrSlots(bodySlotsAll, bodySlotsAddr),
		siteBodySlots:   newAddrSlots(bodySlotsAll, bodySlotsSite),
		subnetBodySlots: newAddrSlots(bodySlotsAll, bodySlotsSubnet),
		helper:          helper,
		helperETag:      `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`,
		deliverWake:     make(chan struct{}, 1),
		siteMailState:   map[string]*siteMailBucket{},
		turnstileIssues: map[string]string{},
		turnstileURL:    opts.TurnstileURL,
	}
	clock := func() time.Time { return s.now() }
	s.requestAddr = newTokenBuckets(maxAddressBurst, addressRefill, maxAddressCap, clock)
	s.requestSubnet = newTokenBuckets(maxSubnetBurst, subnetRefill, maxAddressCap, clock)
	s.requestSite = newTokenBuckets(maxSiteBurst, siteRefill, 10000, clock)
	s.staticAddr = newTokenBuckets(maxStaticBurst, staticRefill, maxAddressCap, clock)
	s.messageAddr = newTokenBuckets(maxMessageBurst, messageRefill, maxAddressCap, clock)
	s.messageSubnet = newTokenBuckets(maxMessageSubnetBurst, messageSubnetRefill, maxAddressCap, clock)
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

// Store returns the underlying forms database (nil when the service is unavailable).
func (s *Service) Store() *Store { return s.store }

// SetUnavailable marks the service unavailable; the listener answers 503 and the panel can
// show why.
func (s *Service) SetUnavailable(err error) {
	s.unavailableMu.Lock()
	s.unavailableErr = err
	s.unavailableMu.Unlock()
}

// Unavailable returns the reason forms cannot work, or nil.
func (s *Service) Unavailable() error {
	s.unavailableMu.RLock()
	err := s.unavailableErr
	s.unavailableMu.RUnlock()
	return err
}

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

func (s *Service) defaultTurnstileVerify(ctx context.Context, secret, response string) (TurnstileAnswer, error) {
	// The visitor's address is deliberately not sent to Cloudflare (security review item 9).
	form := "secret=" + url.QueryEscape(secret) + "&response=" + url.QueryEscape(response)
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
		Success    bool     `json:"success"`
		Hostname   string   `json:"hostname"`
		ErrorCodes []string `json:"error-codes"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return TurnstileAnswer{}, err
	}
	return TurnstileAnswer{Success: parsed.Success, Hostname: parsed.Hostname, ErrorCodes: parsed.ErrorCodes}, nil
}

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
	if !ok || !st.Open(s.now()) {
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
	err := s.main.R.QueryRowContext(ctx, `SELECT id, name, state, current_generation, owner_email, forms_enabled, forms_settings,
		(SELECT count(*) FROM site_domains d WHERE d.site_id = sites.id)
		FROM sites WHERE id = ? AND deleted_at IS NULL`, id).Scan(&si.ID, &si.Name, &si.State, &si.Generation, &si.OwnerEmail, &enabled, &raw, &si.Domains)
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

func (s *Service) cachedSite(ctx context.Context, id string) (SiteInfo, error) {
	now := s.now()
	s.siteCacheMu.Lock()
	if e, ok := s.siteCache[id]; ok && now.Sub(e.at) < siteCacheTTL && !now.Before(e.at) {
		s.siteCacheMu.Unlock()
		return e.info, nil
	}
	s.siteCacheMu.Unlock()
	si, err := s.SiteByID(ctx, id)
	if err != nil {
		return SiteInfo{}, err
	}
	s.siteCacheMu.Lock()
	s.siteCache[id] = siteCacheEntry{info: si, at: now}
	s.siteCacheMu.Unlock()
	return si, nil
}

// InvalidateSite drops the 2-second site settings cache entry for one site.
func (s *Service) InvalidateSite(id string) {
	s.siteCacheMu.Lock()
	delete(s.siteCache, id)
	s.siteCacheMu.Unlock()
}

// InvalidateAll drops all cached site settings.
func (s *Service) InvalidateAll() {
	s.siteCacheMu.Lock()
	s.siteCache = map[string]siteCacheEntry{}
	s.siteCacheMu.Unlock()
}

// lookupSite resolves a request host to an active site with forms on. Site settings are
// cached for two seconds so a flood does not reach the panel database.
func (s *Service) lookupSite(ctx context.Context, hostport string) (SiteInfo, bool) {
	siteID, ok := s.HostFor(hostport)
	if !ok {
		return SiteInfo{}, false
	}
	si, err := s.cachedSite(ctx, siteID)
	if err != nil || !si.FormsEnabled || si.State != manifest.StateActive || si.Generation <= 0 {
		return SiteInfo{}, false
	}
	if m, err := s.loadManifest(); err == nil {
		si.PublicLang = m.PublicLang
	}
	return si, true
}

func (s *Service) encryptFields(site string, fields []Field) ([]byte, int, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(fields); err != nil {
		return nil, 0, err
	}
	raw := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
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

func (s *Service) ipSalt(ctx context.Context, now time.Time) ([]byte, error) {
	day := dayKey(now, s.loc)
	s.saltMu.Lock()
	defer s.saltMu.Unlock()
	if s.saltDay == day && len(s.salt) > 0 {
		return s.salt, nil
	}
	var salt []byte
	err := s.store.R.QueryRowContext(ctx, `SELECT salt FROM form_ip_salts WHERE day = ?`, day).Scan(&salt)
	if errors.Is(err, sql.ErrNoRows) {
		salt = make([]byte, 32)
		if _, rerr := rand.Read(salt); rerr != nil {
			return nil, rerr
		}
		if _, ierr := s.store.W.ExecContext(ctx, `INSERT OR IGNORE INTO form_ip_salts (day, salt, created_at) VALUES (?, ?, ?)`,
			day, salt, now.UnixMilli()); ierr != nil {
			return nil, ierr
		}
		if err := s.store.R.QueryRowContext(ctx, `SELECT salt FROM form_ip_salts WHERE day = ?`, day).Scan(&salt); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	// Salts from earlier days are no longer needed; delete them as soon as a new day starts.
	if _, err := s.store.W.ExecContext(ctx, `DELETE FROM form_ip_salts WHERE day < ?`, day); err != nil {
		return nil, err
	}
	s.saltDay, s.salt = day, salt
	return salt, nil
}

// ipHash is an HMAC with a random per-day salt kept in forms.db: useful for counting for
// one day, impossible to undo later.
func (s *Service) ipHash(ctx context.Context, ip netip.Addr, now time.Time) (string, error) {
	if !ip.IsValid() {
		return "", nil
	}
	salt, err := s.ipSalt(ctx, now)
	if err != nil {
		return "", err
	}
	mac := hmacNew(salt)
	mac.Write([]byte(canonicalIP(ip).String()))
	return hexEncode(mac.Sum(nil)), nil
}

// hashText is the HMAC of the message text with its own key (never plain SHA-256).
func (s *Service) hashText(text string) string {
	mac := hmacNew(s.textKey)
	mac.Write([]byte(text))
	return hexEncode(mac.Sum(nil))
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

// SetTurnstileURL replaces the siteverify endpoint (tests point it at a local server).
func (s *Service) SetTurnstileURL(u string) {
	if u != "" {
		s.turnstileURL = u
	}
}

// Turnstile errors reported by the panel's secret test.
var (
	ErrTurnstileSecretInvalid = errors.New("forms: turnstile secret is not accepted")
	ErrTurnstileUnreachable   = errors.New("forms: turnstile could not be reached")
)

// VerifyTurnstileSecret asks Cloudflare's siteverify with a dummy response: an invalid secret
// gives invalid-input-secret, while any other answer shows the secret itself was accepted.
func (s *Service) VerifyTurnstileSecret(ctx context.Context, secret string) error {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ErrTurnstileSecretInvalid
	}
	vctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ans, err := s.defaultTurnstileVerify(vctx, secret, "zerostack-test")
	if err != nil {
		return ErrTurnstileUnreachable
	}
	if ans.SecretInvalid() {
		return ErrTurnstileSecretInvalid
	}
	return nil
}

// TurnstileProblem returns the last configuration problem recorded for a site, or "".
func (s *Service) TurnstileProblem(ctx context.Context, siteID string) (string, error) {
	if s.store == nil {
		return "", nil
	}
	var problem string
	err := s.store.R.QueryRowContext(ctx, `SELECT problem FROM form_turnstile_health WHERE site_id = ?`, siteID).Scan(&problem)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return problem, nil
}

// recordTurnstileIssue saves a configuration problem only when it changed.
func (s *Service) recordTurnstileIssue(ctx context.Context, siteID, problem string) {
	if s.store == nil || problem == "" {
		return
	}
	s.issueMu.Lock()
	defer s.issueMu.Unlock()
	if s.turnstileIssues[siteID] == problem {
		return
	}
	_, err := s.store.W.ExecContext(context.WithoutCancel(ctx), `INSERT INTO form_turnstile_health (site_id, problem, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET problem = excluded.problem, updated_at = excluded.updated_at`, siteID, problem, s.now().UnixMilli())
	if err == nil {
		s.turnstileIssues[siteID] = problem
	}
}

// SetTurnstileProblem stores a problem that the panel found.
func (s *Service) SetTurnstileProblem(ctx context.Context, siteID, problem string) {
	s.recordTurnstileIssue(ctx, siteID, problem)
}

// goodTurnstileAnswer removes the warning, but not the one about missing domains: an answer for one domain
// says nothing about the others.
func (s *Service) goodTurnstileAnswer(ctx context.Context, siteID string) {
	s.issueMu.Lock()
	known := s.turnstileIssues[siteID]
	s.issueMu.Unlock()
	if known == "" {
		// Nothing noted since the start: look once what an earlier run left.
		if p, err := s.TurnstileProblem(ctx, siteID); err != nil || p == TurnstileProblemDomains {
			return
		}
	}
	if known != TurnstileProblemDomains {
		s.clearTurnstileIssue(ctx, siteID)
	}
}

// ClearTurnstileProblem removes the stored warning after a successful secret test or a
// settings change.
func (s *Service) ClearTurnstileProblem(ctx context.Context, siteID string) {
	s.clearTurnstileIssue(ctx, siteID)
}

// clearTurnstileIssue removes the warning after a good answer (or after settings changed).
func (s *Service) clearTurnstileIssue(ctx context.Context, siteID string) {
	if s.store == nil {
		return
	}
	s.issueMu.Lock()
	known, seen := s.turnstileIssues[siteID]
	if !seen {
		var cur string
		err := s.store.R.QueryRowContext(ctx, `SELECT problem FROM form_turnstile_health WHERE site_id = ?`, siteID).Scan(&cur)
		if errors.Is(err, sql.ErrNoRows) {
			s.turnstileIssues[siteID] = ""
			s.issueMu.Unlock()
			return
		}
		if err != nil {
			s.issueMu.Unlock()
			return
		}
		known = cur
		s.turnstileIssues[siteID] = cur
	}
	if known == "" {
		s.issueMu.Unlock()
		return
	}
	s.turnstileIssues[siteID] = ""
	s.issueMu.Unlock()
	_, _ = s.store.W.ExecContext(context.WithoutCancel(ctx), `UPDATE form_turnstile_health SET problem = '', updated_at = ? WHERE site_id = ? AND problem <> ''`, s.now().UnixMilli(), siteID)
}
