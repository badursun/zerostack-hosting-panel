package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/revision"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Setting keys in the settings table. Secrets are stored encrypted in the secrets table.
const (
	keyPrimary         = "mail.primary"
	keyFallbackEnabled = "mail.fallback_enabled"
	keyDigestEnabled   = "mail.digest_enabled"
	keyHealthDaily     = "mail.health_daily_enabled"
	keyRecipients      = "mail.recipients"
	keyRetentionDays   = "mail.retention_days"
	keyLanguage        = "mail.language"
	keySMTPHost        = "mail.smtp.host"
	keySMTPPort        = "mail.smtp.port"
	keySMTPUsername    = "mail.smtp.username"
	keySMTPTLS         = "mail.smtp.tls"
	keySMTPFrom        = "mail.smtp.from"
	keyResendFrom      = "mail.resend.from"
	keyFormMailsHour   = "mail.form_mails_per_hour"
	keyFormMailsDay    = "mail.form_mails_per_day"

	secretSMTPPassword = "mail.smtp.password"
	secretResendAPIKey = "mail.resend.api_key"
)

// TLS modes for SMTP.
const (
	TLSStartTLS = "starttls"
	TLSImplicit = "tls"
	TLSNone     = "none"
)

// Defaults.
const (
	DefaultRetentionDays = 180
	DefaultLanguage      = "auto"
	MaxRecipients        = 20

	DefaultFormMailsPerHour = 60
	DefaultFormMailsPerDay  = 500
)

// SMTPConfig is the SMTP provider configuration. Password is only present while a new
// value is being saved; PasswordSet/Hint describe the stored secret.
type SMTPConfig struct {
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Username     string `json:"username"`
	TLS          string `json:"tls"`
	From         string `json:"from"`
	Password     string `json:"-"`
	PasswordSet  bool   `json:"-"`
	PasswordHint string `json:"-"`
}

// ResendConfig is the Resend provider configuration. APIKey follows the same rule as the
// SMTP password.
type ResendConfig struct {
	From       string `json:"from"`
	APIKey     string `json:"-"`
	APIKeySet  bool   `json:"-"`
	APIKeyHint string `json:"-"`
}

// Settings is the complete mail configuration (P6).
type Settings struct {
	Primary          string       `json:"primary"` // "" | smtp | resend
	FallbackEnabled  bool         `json:"fallback_enabled"`
	DigestEnabled    bool         `json:"digest_enabled"`
	HealthDaily      bool         `json:"health_daily_enabled"`
	Recipients       []string     `json:"recipients"`
	RetentionDays    int          `json:"retention_days"`
	Language         string       `json:"language"` // auto | catalog language
	FormMailsPerHour int          `json:"form_mails_per_hour"`
	FormMailsPerDay  int          `json:"form_mails_per_day"`
	SMTP             SMTPConfig   `json:"smtp"`
	Resend           ResendConfig `json:"resend"`

	version string // hash of the stored settings and secrets, set by Store.Load
}

// SettingsVersion returns the version of the complete mail configuration, including the
// revision tokens of its stored secrets (derived from their random nonces, never from the
// secret values or hints). It changes only when the configuration or a secret itself changes,
// not when a reminder or test mail is sent.
func SettingsVersion(st Settings) string {
	if st.version != "" {
		return st.version
	}
	return settingsVersion(st, "none", "none")
}

func settingsVersion(st Settings, smtpSecretRev, resendSecretRev string) string {
	return revision.Of(struct {
		Primary            string   `json:"primary"`
		FallbackEnabled    bool     `json:"fallback_enabled"`
		DigestEnabled      bool     `json:"digest_enabled"`
		HealthDaily        bool     `json:"health_daily_enabled"`
		Recipients         []string `json:"recipients"`
		RetentionDays      int      `json:"retention_days"`
		Language           string   `json:"language"`
		FormMailsPerHour   int      `json:"form_mails_per_hour"`
		FormMailsPerDay    int      `json:"form_mails_per_day"`
		SMTPHost           string   `json:"smtp_host"`
		SMTPPort           int      `json:"smtp_port"`
		SMTPUsername       string   `json:"smtp_username"`
		SMTPTLS            string   `json:"smtp_tls"`
		SMTPFrom           string   `json:"smtp_from"`
		ResendFrom         string   `json:"resend_from"`
		SMTPSecretRevision string   `json:"smtp_secret_revision"`
		ResendSecretRev    string   `json:"resend_secret_revision"`
	}{st.Primary, st.FallbackEnabled, st.DigestEnabled, st.HealthDaily, st.Recipients, st.RetentionDays,
		st.Language, st.FormMailsPerHour, st.FormMailsPerDay, st.SMTP.Host, st.SMTP.Port, st.SMTP.Username,
		st.SMTP.TLS, st.SMTP.From, st.Resend.From, smtpSecretRev, resendSecretRev})
}

// Configured reports whether the SMTP provider has everything needed to send.
func (c SMTPConfig) Configured() bool {
	if !validHost(c.Host) || c.Port < 1 || c.Port > 65535 || !validTLS(c.TLS) || !validFrom(c.From) {
		return false
	}
	if c.TLS == TLSNone && !localRelayHost(c.Host) {
		return false
	}
	if c.Username != "" {
		if c.TLS == TLSNone || (c.Password == "" && !c.PasswordSet) {
			return false
		}
	}
	return true
}

// Configured reports whether the Resend provider has everything needed to send.
func (c ResendConfig) Configured() bool {
	return validFrom(c.From) && (c.APIKey != "" || c.APIKeySet)
}

// IsConfigured reports whether a named provider is complete.
func (s Settings) IsConfigured(provider string) bool {
	switch provider {
	case ProviderSMTP:
		return s.SMTP.Configured()
	case ProviderResend:
		return s.Resend.Configured()
	}
	return false
}

// OtherProvider returns the other supported provider name.
func OtherProvider(name string) string {
	switch name {
	case ProviderSMTP:
		return ProviderResend
	case ProviderResend:
		return ProviderSMTP
	}
	return ""
}

func validTLS(v string) bool {
	return v == TLSStartTLS || v == TLSImplicit || v == TLSNone
}

// localRelayHost reports whether host is a loopback name where plain SMTP is allowed.
func localRelayHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "localhost" || h == "127.0.0.1" || h == "::1"
}

func validHost(host string) bool {
	if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t\r\n/\\") {
		return false
	}
	for _, r := range host {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// validEmail checks a bare address (no display name).
func validEmail(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return false
	}
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || domain == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return false
	}
	return true
}

// validFrom accepts a bare address or "Name <address>".
func validFrom(s string) bool {
	if s == "" || strings.ContainsAny(s, "\r\n") || len(s) > 320 {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address == "" || !strings.Contains(a.Address, "@") {
		return false
	}
	local, domain, ok := strings.Cut(a.Address, "@")
	return ok && local != "" && domain != "" && strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

// Normalize trims and fills defaults without validating.
func Normalize(in Settings) Settings {
	in.Primary = strings.ToLower(strings.TrimSpace(in.Primary))
	in.Language = strings.ToLower(strings.TrimSpace(in.Language))
	if in.Language == "" {
		in.Language = DefaultLanguage
	}
	if in.RetentionDays == 0 {
		in.RetentionDays = DefaultRetentionDays
	}
	if in.FormMailsPerHour == 0 {
		in.FormMailsPerHour = DefaultFormMailsPerHour
	}
	if in.FormMailsPerDay == 0 {
		in.FormMailsPerDay = DefaultFormMailsPerDay
	}
	in.SMTP.Host = strings.TrimSpace(in.SMTP.Host)
	in.SMTP.Username = strings.TrimSpace(in.SMTP.Username)
	in.SMTP.TLS = strings.ToLower(strings.TrimSpace(in.SMTP.TLS))
	if in.SMTP.TLS == "" {
		in.SMTP.TLS = TLSStartTLS
	}
	in.SMTP.From = strings.TrimSpace(in.SMTP.From)
	if in.SMTP.Port == 0 {
		if in.SMTP.TLS == TLSImplicit {
			in.SMTP.Port = 465
		} else {
			in.SMTP.Port = 587
		}
	}
	in.Resend.From = strings.TrimSpace(in.Resend.From)
	in.Resend.APIKey = strings.TrimSpace(in.Resend.APIKey)
	var recipients []string
	seen := map[string]bool{}
	for _, r := range in.Recipients {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		key := strings.ToLower(r)
		if seen[key] {
			continue
		}
		seen[key] = true
		recipients = append(recipients, r)
	}
	in.Recipients = recipients
	return in
}

// Validate normalizes and checks a settings value. It returns API error codes, never prose.
func Validate(in Settings, cats i18n.Catalogs) (Settings, error) {
	norm := Normalize(in)
	if len(norm.Recipients) > MaxRecipients {
		return norm, refusal("mail.too_many_recipients", map[string]any{"max": MaxRecipients})
	}
	for _, r := range norm.Recipients {
		if !validEmail(r) {
			return norm, refusal("mail.invalid_recipient", map[string]any{"recipient": r})
		}
	}
	switch norm.Primary {
	case "", ProviderSMTP, ProviderResend:
	default:
		return norm, refusal("mail.primary_invalid", nil)
	}

	if norm.SMTP.Host != "" && !validHost(norm.SMTP.Host) {
		return norm, refusal("mail.smtp_host_invalid", nil)
	}
	if !validTLS(norm.SMTP.TLS) {
		return norm, refusal("mail.tls_invalid", nil)
	}
	if norm.SMTP.Port < 0 || norm.SMTP.Port > 65535 {
		return norm, refusal("mail.smtp_port_invalid", nil)
	}
	if norm.SMTP.TLS == TLSNone && norm.SMTP.Host != "" && !localRelayHost(norm.SMTP.Host) {
		return norm, refusal("mail.smtp_none_not_localhost", nil)
	}
	if norm.SMTP.From != "" && !validFrom(norm.SMTP.From) {
		return norm, refusal("mail.from_invalid", nil)
	}
	if norm.Resend.From != "" && !validFrom(norm.Resend.From) {
		return norm, refusal("mail.from_invalid", nil)
	}
	if norm.SMTP.Username != "" {
		if norm.SMTP.TLS == TLSNone {
			return norm, refusal("mail.smtp_auth_requires_tls", nil)
		}
		if norm.SMTP.Password == "" && !norm.SMTP.PasswordSet {
			return norm, refusal("mail.smtp_password_required", nil)
		}
	} else if norm.SMTP.Password != "" {
		return norm, refusal("mail.smtp_username_required", nil)
	}

	if norm.Primary != "" && !norm.IsConfigured(norm.Primary) {
		return norm, refusal("mail.provider_incomplete", map[string]any{"provider": norm.Primary})
	}
	if norm.FallbackEnabled {
		if norm.Primary == "" {
			return norm, refusal("mail.fallback_requires_primary", nil)
		}
		other := OtherProvider(norm.Primary)
		if !norm.IsConfigured(other) {
			return norm, refusal("mail.fallback_requires_other", map[string]any{"provider": other})
		}
	}
	if norm.RetentionDays < 1 || norm.RetentionDays > 3650 {
		return norm, refusal("mail.retention_invalid", nil)
	}
	if norm.Language != "auto" && !slices.Contains(cats.Languages(), norm.Language) {
		return norm, refusal("mail.language_invalid", nil)
	}
	if norm.FormMailsPerHour < 1 || norm.FormMailsPerHour > 100000 || norm.FormMailsPerDay < 1 || norm.FormMailsPerDay > 100000 {
		return norm, refusal("mail.form_mail_limit_invalid", nil)
	}
	return norm, nil
}

// ResolveLanguage returns the language for an e-mail: the explicit setting, or the public
// pages language when set to a concrete language, falling back to English.
func ResolveLanguage(language, publicPages string, cats i18n.Catalogs) string {
	lang := language
	if lang == "" || lang == "auto" {
		lang = publicPages
	}
	if lang == "" || lang == "auto" || !slices.Contains(cats.Languages(), lang) {
		return i18n.Source
	}
	return lang
}

// Store reads and writes mail settings and their secrets.
type Store struct {
	db      *db.DB
	secrets *secrets.Box
}

// NewStore creates a settings store.
func NewStore(d *db.DB, box *secrets.Box) *Store {
	return &Store{db: d, secrets: box}
}

// Load returns the stored settings with secret presence and hints, never secret values.
func (st *Store) Load(ctx context.Context) (Settings, error) {
	s := Settings{
		Recipients:       []string{},
		RetentionDays:    DefaultRetentionDays,
		Language:         DefaultLanguage,
		DigestEnabled:    true,
		FormMailsPerHour: DefaultFormMailsPerHour,
		FormMailsPerDay:  DefaultFormMailsPerDay,
		SMTP:             SMTPConfig{TLS: TLSStartTLS, Port: 587},
	}
	rows, err := st.db.R.QueryContext(ctx, `SELECT key, value FROM settings WHERE key LIKE 'mail.%'`)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	vals := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return s, err
		}
		vals[k] = v
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	get := func(key, def string) string {
		if v, ok := vals[key]; ok {
			return v
		}
		return def
	}
	s.Primary = get(keyPrimary, "")
	s.FallbackEnabled = get(keyFallbackEnabled, "false") == "true"
	s.DigestEnabled = get(keyDigestEnabled, "true") == "true"
	s.HealthDaily = get(keyHealthDaily, "false") == "true"
	if raw := vals[keyRecipients]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &s.Recipients); err != nil {
			return s, err
		}
		if s.Recipients == nil {
			s.Recipients = []string{}
		}
	}
	if raw := vals[keyRetentionDays]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return s, err
		}
		s.RetentionDays = n
	}
	s.Language = get(keyLanguage, DefaultLanguage)
	if raw := vals[keyFormMailsHour]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return s, err
		}
		s.FormMailsPerHour = n
	}
	if raw := vals[keyFormMailsDay]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return s, err
		}
		s.FormMailsPerDay = n
	}
	s.SMTP.Host = get(keySMTPHost, "")
	if raw := vals[keySMTPPort]; raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return s, err
		}
		s.SMTP.Port = n
	}
	s.SMTP.Username = get(keySMTPUsername, "")
	s.SMTP.TLS = get(keySMTPTLS, TLSStartTLS)
	s.SMTP.From = get(keySMTPFrom, "")
	s.Resend.From = get(keyResendFrom, "")

	if v, err := st.secrets.Get(ctx, secretSMTPPassword); err == nil {
		s.SMTP.PasswordSet, s.SMTP.PasswordHint = true, secrets.Hint(v)
	} else if !errors.Is(err, secrets.ErrNotFound) {
		return s, err
	}
	if v, err := st.secrets.Get(ctx, secretResendAPIKey); err == nil {
		s.Resend.APIKeySet, s.Resend.APIKeyHint = true, secrets.Hint(v)
	} else if !errors.Is(err, secrets.ErrNotFound) {
		return s, err
	}
	smtpRev, err := st.secrets.Revision(ctx, secretSMTPPassword)
	if err != nil {
		return s, err
	}
	resendRev, err := st.secrets.Revision(ctx, secretResendAPIKey)
	if err != nil {
		return s, err
	}
	s.version = settingsVersion(s, smtpRev, resendRev)
	return s, nil
}

// Save stores the validated settings. A non-empty Password or APIKey replaces the stored
// secret; an empty one keeps the existing secret. Settings and secrets share one transaction.
func (st *Store) Save(ctx context.Context, s Settings) error {
	return st.save(ctx, s, "")
}

// save stores the settings and secrets atomically; forget names a provider whose secret is
// removed in the same transaction (used when a provider is disconnected).
func (st *Store) save(ctx context.Context, s Settings, forget string) error {
	recipients, err := json.Marshal(s.Recipients)
	if err != nil {
		return err
	}
	if s.Recipients == nil {
		recipients = []byte("[]")
	}
	now := time.Now().UnixMilli()
	kv := []struct{ k, v string }{
		{keyPrimary, s.Primary},
		{keyFallbackEnabled, strconv.FormatBool(s.FallbackEnabled)},
		{keyDigestEnabled, strconv.FormatBool(s.DigestEnabled)},
		{keyHealthDaily, strconv.FormatBool(s.HealthDaily)},
		{keyRecipients, string(recipients)},
		{keyRetentionDays, strconv.Itoa(s.RetentionDays)},
		{keyLanguage, s.Language},
		{keyFormMailsHour, strconv.Itoa(s.FormMailsPerHour)},
		{keyFormMailsDay, strconv.Itoa(s.FormMailsPerDay)},
		{keySMTPHost, s.SMTP.Host},
		{keySMTPPort, strconv.Itoa(s.SMTP.Port)},
		{keySMTPUsername, s.SMTP.Username},
		{keySMTPTLS, s.SMTP.TLS},
		{keySMTPFrom, s.SMTP.From},
		{keyResendFrom, s.Resend.From},
	}
	return st.db.Tx(ctx, func(tx *sql.Tx) error {
		for _, e := range kv {
			if _, err := tx.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, e.k, e.v, now); err != nil {
				return err
			}
		}
		if s.SMTP.Password != "" {
			if err := st.secrets.SetTx(ctx, tx, secretSMTPPassword, s.SMTP.Password); err != nil {
				return err
			}
		}
		if s.Resend.APIKey != "" {
			if err := st.secrets.SetTx(ctx, tx, secretResendAPIKey, s.Resend.APIKey); err != nil {
				return err
			}
		}
		switch forget {
		case ProviderSMTP:
			if err := st.secrets.DeleteTx(ctx, tx, secretSMTPPassword); err != nil {
				return err
			}
		case ProviderResend:
			if err := st.secrets.DeleteTx(ctx, tx, secretResendAPIKey); err != nil {
				return err
			}
		}
		return nil
	})
}

// PublicPagesLanguage returns the stored public pages language ("" when unset).
func (st *Store) PublicPagesLanguage(ctx context.Context) (string, error) {
	var v string
	err := st.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}

func (st *Store) smtpPassword(ctx context.Context, cfg SMTPConfig) (string, error) {
	if cfg.Password != "" {
		return cfg.Password, nil
	}
	return st.secrets.Get(ctx, secretSMTPPassword)
}

func (st *Store) resendAPIKey(ctx context.Context, cfg ResendConfig) (string, error) {
	if cfg.APIKey != "" {
		return cfg.APIKey, nil
	}
	return st.secrets.Get(ctx, secretResendAPIKey)
}
