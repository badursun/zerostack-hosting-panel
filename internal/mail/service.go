package mail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// ErrNotConfigured means the selected mail provider is incomplete or lacks its secret.
var ErrNotConfigured = &Error{Code: "mail.not_configured"}

// Service owns mail settings, reminder planning and delivery.
type Service struct {
	db         *db.DB
	store      *Store
	cats       i18n.Catalogs
	jobs       *jobs.Runner
	log        *slog.Logger
	panelHost  string
	panelBase  string
	loc        *time.Location
	now        func() time.Time
	active     sync.Map   // message id → struct{} while this process is sending it
	settingsMu sync.Mutex // serialises configuration saves with their version checks

	// Test hooks (unexported, set only by tests in this package).
	smtpRootCAs     *x509.CertPool
	smtpDialTimeout time.Duration
	smtpTimeout     time.Duration
	resendBaseURL   string
	resendClient    *http.Client
	resendTimeout   time.Duration
}

// NewService builds the mail service.
func NewService(d *db.DB, box *secrets.Box, runner *jobs.Runner, cats i18n.Catalogs, panelHost, panelBase string, loc *time.Location, log *slog.Logger) *Service {
	if loc == nil {
		loc = time.UTC
	}
	return &Service{
		db: d, store: NewStore(d, box), cats: cats, jobs: runner, log: log,
		panelHost: panelHost, panelBase: strings.TrimSuffix(panelBase, "/") + "/",
		loc: loc, now: time.Now,
	}
}

func (s *Service) clock() time.Time { return s.now() }

// SetClock sets the service's time source; nil restores time.Now. Tests use it to pin the
// current day instead of depending on the wall clock.
func (s *Service) SetClock(now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	s.now = now
}

// LoadSettings returns the stored mail settings (secrets masked).
func (s *Service) LoadSettings(ctx context.Context) (Settings, error) {
	return s.store.Load(ctx)
}

// AvailableLanguages returns the shipped mail languages (source first).
func (s *Service) AvailableLanguages() []string {
	return s.cats.Languages()
}

// UpdateSettings validates and saves mail settings. Empty Password/APIKey values keep the
// stored secrets.
func (s *Service) UpdateSettings(ctx context.Context, in Settings) (Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.updateSettingsLocked(ctx, in)
}

// UpdateSettingsVersion saves the complete mail configuration only when the caller read the
// same version; a missing or stale version is refused with a conflict.
func (s *Service) UpdateSettingsVersion(ctx context.Context, version string, in Settings) (Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cur, err := s.store.Load(ctx)
	if err != nil {
		return Settings{}, err
	}
	if version == "" || version != cur.version {
		return Settings{}, refusal(revision.ConflictCode)
	}
	return s.updateSettingsLocked(ctx, in)
}

func (s *Service) updateSettingsLocked(ctx context.Context, in Settings) (Settings, error) {
	cur, err := s.store.Load(ctx)
	if err != nil {
		return Settings{}, err
	}
	in.SMTP.PasswordSet, in.SMTP.PasswordHint = cur.SMTP.PasswordSet, cur.SMTP.PasswordHint
	in.Resend.APIKeySet, in.Resend.APIKeyHint = cur.Resend.APIKeySet, cur.Resend.APIKeyHint
	// A stored SMTP password only belongs to the server/user/TLS it was entered for. If the
	// target changes while the password field is left empty, ask for the password again
	// (the same rule the backup storage settings use).
	normIn := Normalize(in)
	sameTarget := strings.EqualFold(normIn.SMTP.Host, cur.SMTP.Host) &&
		normIn.SMTP.Port == cur.SMTP.Port &&
		normIn.SMTP.Username == cur.SMTP.Username &&
		normIn.SMTP.TLS == cur.SMTP.TLS
	if !sameTarget && normIn.SMTP.Username != "" && normIn.SMTP.Password == "" {
		in.SMTP.PasswordSet, in.SMTP.PasswordHint = false, ""
	}
	norm, err := Validate(in, s.cats)
	if err != nil {
		return Settings{}, err
	}
	if err := s.store.Save(ctx, norm); err != nil {
		return Settings{}, err
	}
	return s.store.Load(ctx)
}

// Secrets used for sanitizing error text (never logged or returned themselves).
func (s *Service) secretValues(ctx context.Context, st Settings) []string {
	var out []string
	for _, cfg := range []SMTPConfig{st.SMTP} {
		if v, err := s.store.smtpPassword(ctx, cfg); err == nil && v != "" {
			out = append(out, v)
		}
	}
	if v, err := s.store.resendAPIKey(ctx, st.Resend); err == nil && v != "" {
		out = append(out, v)
	}
	return out
}

func (s *Service) providerFor(ctx context.Context, st Settings, name string) (Provider, error) {
	switch name {
	case ProviderSMTP:
		cfg := st.SMTP
		if !cfg.Configured() {
			return nil, ErrNotConfigured
		}
		if cfg.Username != "" && cfg.Password == "" {
			pw, err := s.store.smtpPassword(ctx, cfg)
			if errors.Is(err, secrets.ErrNotFound) {
				return nil, ErrNotConfigured
			}
			if err != nil {
				return nil, err
			}
			cfg.Password = pw
		}
		p := NewSMTPProvider(cfg)
		p.rootCAs = s.smtpRootCAs
		if s.smtpDialTimeout > 0 {
			p.DialTimeout = s.smtpDialTimeout
		}
		if s.smtpTimeout > 0 {
			p.Timeout = s.smtpTimeout
		}
		return p, nil
	case ProviderResend:
		cfg := st.Resend
		if !cfg.Configured() {
			return nil, ErrNotConfigured
		}
		if cfg.APIKey == "" {
			key, err := s.store.resendAPIKey(ctx, cfg)
			if errors.Is(err, secrets.ErrNotFound) {
				return nil, ErrNotConfigured
			}
			if err != nil {
				return nil, err
			}
			cfg.APIKey = key
		}
		p := NewResendProvider(cfg)
		if s.resendBaseURL != "" {
			p.BaseURL = s.resendBaseURL
		}
		if s.resendClient != nil {
			p.Client = s.resendClient
		}
		if s.resendTimeout > 0 {
			p.Timeout = s.resendTimeout
		}
		return p, nil
	default:
		return nil, ErrNotConfigured
	}
}

// RecipientHash is the short stable recipient hash used in message keys and Message-IDs.
func RecipientHash(recipient string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(recipient))))
	return hex.EncodeToString(sum[:8])
}

// MessageKey returns the stable key of one message (provider idempotency key and Message-ID
// local part): <event key>.<recipient hash>.
func MessageKey(eventKey, recipient string) string {
	return eventKey + "." + RecipientHash(recipient)
}

func sanitizeLocalPart(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := b.String()
	if len(out) > 120 {
		out = out[:120]
	}
	if out == "" {
		out = "message"
	}
	return out
}

func (s *Service) messageID(key string) string {
	host := s.panelHost
	if host == "" {
		host = "localhost"
	}
	return "<" + sanitizeLocalPart(key) + "@" + host + ">"
}

func (s *Service) senderFor(st Settings, provider string) string {
	if provider == ProviderSMTP {
		return st.SMTP.From
	}
	return st.Resend.From
}

// SendTestResult is what the "send test e-mail" endpoint returns.
type SendTestResult struct {
	Outcome           string `json:"outcome"`
	Provider          string `json:"provider"`
	Reason            string `json:"reason,omitempty"`
	ProviderMessageID string `json:"provider_message_id,omitempty"`
	Error             string `json:"error,omitempty"`
}

// RemoveProvider forgets a provider's settings and secret for trusted internal callers.
func (s *Service) RemoveProvider(ctx context.Context, name string) (Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	return s.removeProviderLocked(ctx, name)
}

// RemoveProviderVersion forgets a provider only when the caller read the same configuration.
func (s *Service) RemoveProviderVersion(ctx context.Context, version, name string) (Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	cur, err := s.store.Load(ctx)
	if err != nil {
		return Settings{}, err
	}
	if version == "" || version != cur.version {
		return Settings{}, refusal(revision.ConflictCode)
	}
	return s.removeProviderLocked(ctx, name)
}

func (s *Service) removeProviderLocked(ctx context.Context, name string) (Settings, error) {
	if name != ProviderSMTP && name != ProviderResend {
		return Settings{}, refusal("mail.primary_invalid", nil)
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		return Settings{}, err
	}
	switch {
	case st.Primary == name && st.FallbackEnabled:
		st.Primary = OtherProvider(name)
	case st.Primary == name:
		st.Primary = ""
	}
	st.FallbackEnabled = false
	if name == ProviderSMTP {
		st.SMTP = SMTPConfig{TLS: TLSStartTLS, Port: 587}
	} else {
		st.Resend = ResendConfig{}
	}
	// The order and the forgotten secret change in one transaction: nothing may be sent with
	// half of a configuration and no secret is left behind for a disconnected provider.
	if err := s.store.save(ctx, st, name); err != nil {
		return Settings{}, err
	}
	return s.store.Load(ctx)
}

// SendTest sends one test message through the named provider ("" means the first one), also
// when it is not part of the sending order yet.
func (s *Service) SendTest(ctx context.Context, name, recipient string) (SendTestResult, error) {
	st, err := s.store.Load(ctx)
	if err != nil {
		return SendTestResult{}, err
	}
	recipient = strings.TrimSpace(recipient)
	if recipient == "" {
		if len(st.Recipients) == 0 {
			return SendTestResult{}, refusal("mail.no_recipients", nil)
		}
		recipient = st.Recipients[0]
	}
	if !validEmail(recipient) {
		return SendTestResult{}, refusal("mail.invalid_recipient", map[string]any{"recipient": recipient})
	}
	if name == "" {
		name = st.Primary
	}
	provider, err := s.providerFor(ctx, st, name)
	if err != nil {
		if errors.Is(err, ErrNotConfigured) {
			return SendTestResult{}, ErrNotConfigured
		}
		return SendTestResult{}, err
	}
	publicLang, err := s.store.PublicPagesLanguage(ctx)
	if err != nil {
		return SendTestResult{}, err
	}
	lang := ResolveLanguage(st.Language, publicLang, s.cats)
	now := s.clock().In(s.loc)
	data := TestData{
		Date:     i18n.FormatDate(lang, now.Year(), int(now.Month()), now.Day()),
		Time:     now.Format("15:04"),
		PanelURL: s.panelBase,
	}
	subject, text, html, err := RenderTemplate(lang, tplTest, data)
	if err != nil {
		return SendTestResult{}, err
	}
	randBytes := make([]byte, 8)
	rand.Read(randBytes)
	key := "test." + hex.EncodeToString(randBytes)
	msg := Message{
		Key: key, MessageID: s.messageID(key), From: s.senderFor(st, provider.Name()),
		To: recipient, Subject: subject, Text: text, HTML: html, Helo: s.panelHost,
	}
	sendCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	res, sendErr := provider.Send(sendCtx, msg, key)
	if sendErr != nil {
		res = Result{Outcome: Transient, Error: sendErr.Error()}
	}
	if res.Outcome == "" {
		res.Outcome = Transient
	}
	out := SendTestResult{
		Outcome: string(res.Outcome), Provider: provider.Name(),
		ProviderMessageID: res.ProviderMessageID,
	}
	if res.Outcome != Accepted {
		out.Reason = classifySendTest(provider.Name(), res)
		redact := s.secretValues(ctx, st)
		if u := strings.TrimSpace(st.SMTP.Username); u != "" {
			redact = append(redact, u)
		}
		if h := strings.TrimSpace(st.SMTP.Host); h != "" {
			redact = append(redact, h)
		}
		out.Error = SanitizeDetail(res.Error, redact...)
	}
	return out, nil
}

// formatDateLocalized formats a stored YYYY-MM-DD date for the given language.
func formatDateLocalized(lang, date string) string {
	if d, err := sites.ParseDate(date); err == nil {
		return i18n.FormatDate(lang, d.Y, d.M, d.D)
	}
	return date
}

// messageLocationLabel is used in errors only; never logs message bodies.
func (s *Service) logf(level slog.Level, msg string, args ...any) {
	if s.log != nil {
		s.log.Log(context.Background(), level, msg, args...)
	}
}

// classifySendTest turns a provider's technical result into a small stable reason the panel
// translates into human text with advice for what to do next.
func classifySendTest(provider string, res Result) string {
	if res.Outcome == Accepted {
		return ""
	}
	if res.Outcome == Unknown {
		return "unknown"
	}
	msg := strings.ToLower(res.Error)
	timeout := strings.Contains(msg, "i/o timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timeout")
	if timeout {
		return "timeout"
	}
	netFailure := strings.Contains(msg, "connection refused") || strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "network is unreachable") || strings.Contains(msg, "host is unreachable") ||
		strings.Contains(msg, "read tcp") || strings.Contains(msg, "write tcp") ||
		strings.Contains(msg, "connection reset") || strings.Contains(msg, "broken pipe") || strings.Contains(msg, "eof")
	if provider == ProviderResend {
		status := httpStatus(msg)
		switch {
		case strings.Contains(msg, "not configured"), strings.Contains(msg, "invalid sender"),
			strings.Contains(msg, "cannot encode"), strings.Contains(msg, "cannot build"):
			return "config"
		case strings.Contains(msg, "invalid recipient"), strings.Contains(msg, "recipient"):
			return "recipient"
		case status == 401 || status == 402 || status == 403:
			return "auth"
		case status == 429 || status >= 500:
			return "transient"
		case netFailure:
			return "unreachable"
		default:
			return "rejected"
		}
	}
	switch {
	case strings.Contains(msg, "invalid recipient"), strings.HasPrefix(msg, "rcpt to"):
		return "recipient"
	case strings.Contains(msg, "invalid sender"), strings.Contains(msg, "invalid smtp configuration"),
		strings.Contains(msg, "plain smtp is only allowed"), strings.Contains(msg, "requires tls and a password"),
		strings.Contains(msg, "starttls is not offered"), strings.Contains(msg, "does not offer auth"),
		strings.Contains(msg, "build message"):
		return "config"
	case strings.HasPrefix(msg, "auth"), strings.Contains(msg, ": auth"), strings.Contains(msg, "authentication"):
		return "auth"
	case strings.HasPrefix(msg, "connect"), strings.HasPrefix(msg, "greeting"), strings.HasPrefix(msg, "ehlo"),
		strings.HasPrefix(msg, "starttls"), strings.HasPrefix(msg, "tls handshake"):
		return "unreachable"
	case netFailure:
		return "unreachable"
	case strings.HasPrefix(msg, "message"), strings.HasPrefix(msg, "data"), strings.HasPrefix(msg, "mail from"):
		return "rejected"
	default:
		return "unreachable"
	}
}

// httpStatus reads the three-digit status after "HTTP " in a provider error, or 0.
func httpStatus(msg string) int {
	i := strings.Index(msg, "http ")
	if i < 0 {
		return 0
	}
	rest := msg[i+5:]
	if len(rest) < 3 {
		return 0
	}
	n := 0
	for _, r := range rest[:3] {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}
