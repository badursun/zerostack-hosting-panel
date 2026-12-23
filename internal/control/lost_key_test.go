package control

import (
	"context"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// When the key is lost and a new one is configured, control still starts: what was stored
// under the old key reads as not set, so it can be entered again in the panel.
func TestControlStartsWithSecretsUnderALostKey(t *testing.T) {
	t.Parallel()
	first := newEnv(t)
	dir := first.s.cfg.DataDir
	ctx := context.Background()
	c0, csrf0 := first.login()
	mailBody := `{"primary":"smtp","fallback_enabled":false,"digest_enabled":true,"recipients":["admin@example.com"],"retention_days":180,"language":"en",` +
		`"smtp":{"host":"127.0.0.1","port":2525,"username":"user","tls":"starttls","from":"no-reply@example.com","password":"lost-mail-secret"},` +
		`"resend":{"from":"","api_key":""}}`
	if rec := first.do(req{method: "PUT", path: "/api/mail/settings", cookie: c0, csrf: csrf0, origin: origin, body: withVersion(mailBody, "version", first.mailVersion(t, c0))}); rec.Code != 200 {
		t.Fatalf("mail settings: %d %s", rec.Code, rec.Body.String())
	}
	lost, _ := secrets.ParseKey(secrets.GenerateKey())
	box := secrets.NewBox(lost, first.s.db.W, first.s.db.R)
	if _, err := first.s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1)`, storageSetting,
		`{"endpoint":"https://storage.example.com","region":"auto","bucket":"b","prefix":"zs","access_key":"AKIDEXAMPLE"}`); err != nil {
		t.Fatal(err)
	}
	if err := box.Set(ctx, storageSecret, "lost-secret"); err != nil {
		t.Fatal(err)
	}
	first.s.Close()

	e := newEnvWith(t, func(c *config.Config) { c.DataDir = dir })
	cookie, _ := e.login()
	// The names are listed for the panel; the log names them once, never their values.
	rec := e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie})
	for _, want := range []string{storageSecret, "mail.smtp.password"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("key-backup does not name %s: %s", want, rec.Body.String())
		}
	}
	logs := e.logs.String()
	if strings.Count(logs, `"item":"`+storageSecret+`"`) != 1 || !strings.Contains(logs, secrets.KeyID(lost)) {
		t.Fatalf("the log does not name the unreadable secret once with its key ID:\n%s", logs)
	}
	if strings.Contains(logs, "lost-secret") || strings.Contains(logs, "lost-mail-secret") {
		t.Fatal("the log contains a secret value")
	}
	for _, path := range []string{"/api/backups", "/api/mail/settings", "/api/cloudflare/accounts", "/api/git/accounts", "/api/settings", "/api/key-backup"} {
		if rec := e.do(req{method: "GET", path: path, cookie: cookie}); rec.Code != 200 {
			t.Errorf("%s with secrets under a lost key: %d %s", path, rec.Code, rec.Body.String())
		}
	}
}
