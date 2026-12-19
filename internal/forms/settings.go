package forms

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/revision"
)

// TurnstileSecretFingerprint identifies a stored Turnstile secret without exposing it. Empty
// means no secret is stored.
func TurnstileSecretFingerprint(secret string) string {
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:16])
}

// FormsVersionWithSecret hashes a site's editable forms state (switch, settings and the
// fingerprint of its Turnstile secret). Form message counters, replies and Turnstile checks
// are not part of it.
func FormsVersionWithSecret(enabled bool, st Settings, secretHash string) string {
	return revision.Of(struct {
		Enabled    bool     `json:"enabled"`
		Settings   Settings `json:"settings"`
		SecretHash string   `json:"turnstile_secret_hash"`
	}{enabled, st, secretHash})
}

// FormsVersion hashes the state without a Turnstile secret; SiteVersion includes the stored one.
func FormsVersion(enabled bool, st Settings) string {
	return FormsVersionWithSecret(enabled, st, "")
}

// Error is a refusal with a stable code and optional parameters for the API.
type Error struct {
	Code   string
	Params map[string]any
}

func (e *Error) Error() string { return e.Code }

func refusal(code string, params ...map[string]any) *Error {
	e := &Error{Code: code}
	if len(params) > 0 {
		e.Params = params[0]
	}
	return e
}

// Settings are the per-site form settings stored in sites.forms_settings.
type Settings struct {
	Recipients       []string `json:"recipients"`
	Subject          string   `json:"subject"`
	ThanksPath       string   `json:"thanks_path"`
	RetentionDays    int      `json:"retention_days"`
	MailsPerHour     int      `json:"mails_per_hour"`
	TurnstileSiteKey string   `json:"turnstile_site_key"`
}

// Limits and defaults from P12 §1.
const (
	DefaultSubject       = "New message from {site}"
	DefaultRetentionDays = 30
	DefaultMailsPerHour  = 10
	MaxRecipients        = 5
	MaxSubjectRunes      = 200
	MaxThanksPathRunes   = 500
	MaxFormsPerMessage   = 40
	MaxFieldNameRunes    = 100
	MaxFieldValueRunes   = 5000
)

// DefaultSettings returns the settings for a site that has not changed them.
func DefaultSettings() Settings {
	return Settings{
		Recipients:    []string{},
		Subject:       DefaultSubject,
		RetentionDays: DefaultRetentionDays,
		MailsPerHour:  DefaultMailsPerHour,
	}
}

// ParseSettings decodes forms_settings JSON, filling defaults for omitted keys, then validates.
func ParseSettings(raw json.RawMessage) (Settings, error) {
	if len(strings.TrimSpace(string(raw))) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return DefaultSettings(), nil
	}
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Settings{}, refusal("forms.invalid_settings")
	}
	var st Settings
	if err := json.Unmarshal(raw, &st); err != nil {
		return Settings{}, refusal("forms.invalid_settings")
	}
	if _, ok := probe["retention_days"]; !ok {
		st.RetentionDays = DefaultRetentionDays
	}
	if _, ok := probe["mails_per_hour"]; !ok {
		st.MailsPerHour = DefaultMailsPerHour
	}
	return ValidateSettings(st)
}

// ValidateSettings normalizes and checks settings. It returns API error codes, never prose.
func ValidateSettings(in Settings) (Settings, error) {
	st := in
	var recipients []string
	seen := map[string]bool{}
	for _, r := range st.Recipients {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		key := strings.ToLower(r)
		if seen[key] {
			continue
		}
		if !validEmail(r) {
			return Settings{}, refusal("forms.invalid_recipient", map[string]any{"recipient": r})
		}
		seen[key] = true
		recipients = append(recipients, r)
	}
	if recipients == nil {
		recipients = []string{}
	}
	if len(recipients) > MaxRecipients {
		return Settings{}, refusal("forms.too_many_recipients", map[string]any{"max": MaxRecipients})
	}
	st.Recipients = recipients
	st.Subject = strings.TrimSpace(st.Subject)
	if st.Subject == "" {
		st.Subject = DefaultSubject
	}
	if utf8.RuneCountInString(st.Subject) > MaxSubjectRunes || strings.ContainsFunc(st.Subject, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\r' || r == '\n'
	}) {
		return Settings{}, refusal("forms.invalid_subject")
	}
	st.ThanksPath = strings.TrimSpace(st.ThanksPath)
	if st.ThanksPath != "" {
		if utf8.RuneCountInString(st.ThanksPath) > MaxThanksPathRunes ||
			!strings.HasPrefix(st.ThanksPath, "/") || strings.HasPrefix(st.ThanksPath, "//") ||
			strings.ContainsAny(st.ThanksPath, "\\\r\n") || strings.ContainsFunc(st.ThanksPath, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return Settings{}, refusal("forms.invalid_thanks_path")
		}
	}
	switch st.RetentionDays {
	case 0, 7, 30, 90:
	default:
		return Settings{}, refusal("forms.invalid_retention")
	}
	if st.MailsPerHour < 1 || st.MailsPerHour > 60 {
		return Settings{}, refusal("forms.invalid_mails_per_hour")
	}
	st.TurnstileSiteKey = strings.TrimSpace(st.TurnstileSiteKey)
	if len(st.TurnstileSiteKey) > 200 || strings.ContainsAny(st.TurnstileSiteKey, " \t\r\n") ||
		strings.ContainsFunc(st.TurnstileSiteKey, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return Settings{}, refusal("forms.invalid_turnstile_key")
	}
	return st, nil
}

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
