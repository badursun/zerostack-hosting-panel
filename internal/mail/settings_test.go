package mail

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var me *Error
	if !errors.As(err, &me) || me.Code != code {
		t.Fatalf("want error %q, got %v", code, err)
	}
}

func TestSettingsValidationRules(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	cases := []struct {
		name   string
		modify func(*Settings)
		code   string
	}{
		{"primary smtp incomplete", func(s *Settings) { s.Primary = ProviderSMTP }, "mail.provider_incomplete"},
		{"primary resend incomplete", func(s *Settings) { s.Primary = ProviderResend }, "mail.provider_incomplete"},
		{"plain smtp on a remote host", func(s *Settings) {
			s.SMTP.Host, s.SMTP.TLS = "smtp.example.com", TLSNone
		}, "mail.smtp_none_not_localhost"},
		{"auth without tls", func(s *Settings) {
			s.SMTP.Username, s.SMTP.Password, s.SMTP.TLS = "u", "p", TLSNone
		}, "mail.smtp_auth_requires_tls"},
		{"username without password", func(s *Settings) { s.SMTP.Username = "u" }, "mail.smtp_password_required"},
		{"password without username", func(s *Settings) { s.SMTP.Password = "p" }, "mail.smtp_username_required"},
		{"fallback needs primary", func(s *Settings) { s.FallbackEnabled = true }, "mail.fallback_requires_primary"},
		{"invalid recipient", func(s *Settings) { s.Recipients = []string{"not-an-email"} }, "mail.invalid_recipient"},
		{"invalid retention", func(s *Settings) { s.RetentionDays = 4000 }, "mail.retention_invalid"},
		{"invalid language", func(s *Settings) { s.Language = "xx" }, "mail.language_invalid"},
		{"invalid from", func(s *Settings) { s.SMTP.From = "nobody" }, "mail.from_invalid"},
		{"crlf in from", func(s *Settings) { s.SMTP.From = "a@example.com\r\nBcc: x@example.com" }, "mail.from_invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := Settings{Recipients: []string{"admin@example.com"}, RetentionDays: 180, Language: "en",
				SMTP: SMTPConfig{TLS: TLSStartTLS, Port: 587, From: "no-reply@example.com"}}
			tc.modify(&st)
			_, err := e.svc.UpdateSettings(ctx, st)
			wantCode(t, err, tc.code)
		})
	}
}

func TestSettingsPrivateRelayAndFallbackRules(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	// A relay on a private network is allowed with TLS.
	st := Settings{
		Primary: ProviderSMTP, Recipients: []string{"admin@example.com"}, RetentionDays: 180, Language: "en",
		SMTP: SMTPConfig{Host: "10.0.0.5", Port: 587, TLS: TLSStartTLS, From: "no-reply@example.com"},
	}
	if _, err := e.svc.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("private relay refused: %v", err)
	}
	// Enabling fallback requires the other provider to be configured.
	st.FallbackEnabled = true
	_, err := e.svc.UpdateSettings(ctx, st)
	wantCode(t, err, "mail.fallback_requires_other")
	st.Resend = ResendConfig{From: "no-reply@example.com", APIKey: "re_key_1234567890"}
	if _, err := e.svc.UpdateSettings(ctx, st); err != nil {
		t.Fatalf("fallback with resend configured refused: %v", err)
	}
}

func TestSettingsSecretsAreMaskedAndEncrypted(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	const pw = "s3cr3t-password-9999"
	const key = "re_secret_api_key_9876"
	st := Settings{
		Primary: ProviderSMTP, Recipients: []string{"admin@example.com"}, RetentionDays: 180, Language: "en",
		SMTP:   SMTPConfig{Host: "127.0.0.1", Port: 2525, TLS: TLSStartTLS, Username: "user", From: "no-reply@example.com", Password: pw},
		Resend: ResendConfig{From: "no-reply@example.com", APIKey: key},
	}
	saved, err := e.svc.UpdateSettings(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.SMTP.PasswordSet || saved.SMTP.Password != "" || saved.SMTP.PasswordHint == "" || strings.Contains(saved.SMTP.PasswordHint, pw) {
		t.Fatalf("smtp secret view: %+v", saved.SMTP)
	}
	if !saved.Resend.APIKeySet || saved.Resend.APIKey != "" || saved.Resend.APIKeyHint == "" {
		t.Fatalf("resend secret view: %+v", saved.Resend)
	}
	// Settings table must not hold the secret.
	rows, err := e.db.R.Query(`SELECT key, value FROM settings WHERE key LIKE 'mail.%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		_ = rows.Scan(&k, &v)
		if strings.Contains(v, pw) || strings.Contains(v, key) {
			t.Fatalf("secret stored in settings %s", k)
		}
	}
	rows.Close()
	// Secrets table holds ciphertext, not plaintext.
	var ciphertext []byte
	if err := e.db.R.QueryRow(`SELECT ciphertext FROM secrets WHERE name = ?`, secretSMTPPassword).Scan(&ciphertext); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ciphertext), pw) {
		t.Fatal("password stored in plaintext")
	}
	// Updating other fields with an empty password keeps the stored secret.
	st.SMTP.Password = ""
	st.Recipients = []string{"ops@example.com"}
	saved, err = e.svc.UpdateSettings(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.SMTP.PasswordSet || len(saved.Recipients) != 1 || saved.Recipients[0] != "ops@example.com" {
		t.Fatalf("secret lost on update: %+v", saved)
	}
	decoded, err := e.svc.store.smtpPassword(ctx, saved.SMTP)
	if err != nil || decoded != pw {
		t.Fatalf("stored password changed: %q %v", decoded, err)
	}
}

func TestResolveLanguage(t *testing.T) {
	e := newTestEnv(t)
	cats := e.svc.cats
	if got := ResolveLanguage("auto", "tr", cats); got != "tr" {
		t.Fatalf("auto -> %q", got)
	}
	if got := ResolveLanguage("auto", "", cats); got != "en" {
		t.Fatalf("auto default -> %q", got)
	}
	if got := ResolveLanguage("tr", "en", cats); got != "tr" {
		t.Fatalf("explicit -> %q", got)
	}
	if got := ResolveLanguage("auto", "xx", cats); got != "en" {
		t.Fatalf("unknown fallback -> %q", got)
	}
}

func TestSanitizeError(t *testing.T) {
	msg := "send failed: Authorization: Bearer abc.def.ghi password=hunter2 api_key: re_secret"
	out := SanitizeError(msg, "re_secret")
	for _, leak := range []string{"hunter2", "abc.def.ghi", "re_secret"} {
		if strings.Contains(out, leak) {
			t.Fatalf("leak %q in %q", leak, out)
		}
	}
	long := strings.Repeat("x", 900)
	if len(SanitizeError(long)) != 500 {
		t.Fatalf("cap broken: %d", len(SanitizeError(long)))
	}
}

func TestSettingsCredentialTargetChangeRequiresPassword(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	base := Settings{
		Primary: ProviderSMTP, Recipients: []string{"admin@example.com"}, RetentionDays: 180, Language: "en",
		SMTP: SMTPConfig{Host: "127.0.0.1", Port: 2525, TLS: TLSStartTLS, Username: "user", From: "no-reply@example.com", Password: "first-password-1111"},
	}
	if _, err := e.svc.UpdateSettings(ctx, base); err != nil {
		t.Fatal(err)
	}
	// Same target with an empty password keeps the stored secret.
	same := base
	same.SMTP.Password = ""
	if saved, err := e.svc.UpdateSettings(ctx, same); err != nil || !saved.SMTP.PasswordSet {
		t.Fatalf("same target keep: %+v %v", saved.SMTP, err)
	}
	// Changing host, port, username or TLS requires the password again.
	mutations := map[string]func(*SMTPConfig){
		"host":     func(c *SMTPConfig) { c.Host = "127.0.0.2" },
		"port":     func(c *SMTPConfig) { c.Port = 2526 },
		"username": func(c *SMTPConfig) { c.Username = "other" },
		"tls":      func(c *SMTPConfig) { c.TLS = TLSImplicit },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			st := base
			st.SMTP.Password = ""
			mutate(&st.SMTP)
			_, err := e.svc.UpdateSettings(ctx, st)
			wantCode(t, err, "mail.smtp_password_required")
		})
	}
	// With a new password the target change is accepted and stored.
	moved := base
	moved.SMTP.Host = "127.0.0.2"
	moved.SMTP.Password = "second-password-2222"
	if _, err := e.svc.UpdateSettings(ctx, moved); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.store.smtpPassword(ctx, SMTPConfig{})
	if err != nil || got != "second-password-2222" {
		t.Fatalf("stored password: %q %v", got, err)
	}
}

func TestSettingsSaveIsAtomicWithSecret(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	st := Settings{
		Primary: ProviderSMTP, Recipients: []string{"admin@example.com"}, RetentionDays: 180, Language: "en",
		SMTP: SMTPConfig{Host: "127.0.0.1", Port: 2525, TLS: TLSStartTLS, Username: "user", From: "no-reply@example.com", Password: "first-password-1111"},
	}
	if _, err := e.svc.UpdateSettings(ctx, st); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`CREATE TRIGGER fail_host_update BEFORE UPDATE ON settings
		WHEN NEW.key = 'mail.smtp.host' BEGIN SELECT RAISE(ABORT, 'boom'); END`); err != nil {
		t.Fatal(err)
	}
	changed := st
	changed.SMTP.Host = "127.0.0.2"
	changed.SMTP.Password = "second-password-2222"
	if _, err := e.svc.UpdateSettings(ctx, changed); err == nil {
		t.Fatal("settings update unexpectedly succeeded")
	}
	// The settings update failed, so its transaction rolled back the new secret too: the old
	// host stays paired with the old password.
	got, err := e.svc.store.smtpPassword(ctx, SMTPConfig{})
	if err != nil || got != "first-password-1111" {
		t.Fatalf("secret after rollback: %q %v", got, err)
	}
	loaded, err := e.svc.LoadSettings(ctx)
	if err != nil || loaded.SMTP.Host != "127.0.0.1" || loaded.SMTP.PasswordHint != "••••1111" {
		t.Fatalf("settings changed despite failure: %+v %v", loaded.SMTP, err)
	}
}
