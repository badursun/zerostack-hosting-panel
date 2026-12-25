package control

import (
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

func TestKeyBackupConfirmation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := secrets.KeyID(e.s.key)
	rec := e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"key_id":"`+id+`"`) || !strings.Contains(rec.Body.String(), `"confirmed":false`) {
		t.Fatalf("unconfirmed: %d %s", rec.Code, rec.Body.String())
	}
	// A confirmation for another key does not count.
	rec = e.do(req{method: "POST", path: "/api/key-backup", cookie: cookie, origin: origin, csrf: csrf, body: `{"key_id":"000000000000"}`})
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "key_backup.other_key") {
		t.Fatalf("other key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/key-backup", cookie: cookie, origin: origin, csrf: csrf, body: `{"key_id":"` + id + `"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"confirmed":true`) {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie})
	if !strings.Contains(rec.Body.String(), `"confirmed":true`) {
		t.Fatalf("after confirm: %s", rec.Body.String())
	}
	var n int
	e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'secrets.key_backup_confirmed'`).Scan(&n)
	if n != 1 {
		t.Fatalf("audit entries: %d", n)
	}
	// After a key change (the setting holds the old ID) the panel asks again.
	e.s.db.W.Exec(`UPDATE settings SET value = 'oldkeyid0000' WHERE key = ?`, KeyBackupSettingKey)
	rec = e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie})
	if !strings.Contains(rec.Body.String(), `"confirmed":false`) {
		t.Fatalf("after a key change: %s", rec.Body.String())
	}
	// Signed out: nothing.
	if rec := e.do(req{method: "GET", path: "/api/key-backup"}); rec.Code != 401 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
}

func TestKeyBackupNoticeDismissed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	rec := e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie})
	if !strings.Contains(rec.Body.String(), `"notice_dismissed":false`) {
		t.Fatalf("before: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/key-backup/dismiss", cookie: cookie, origin: origin}); rec.Code != 403 {
		t.Fatalf("without CSRF: %d", rec.Code)
	}
	rec = e.do(req{method: "POST", path: "/api/key-backup/dismiss", cookie: cookie, origin: origin, csrf: csrf})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"notice_dismissed":true`) || !strings.Contains(rec.Body.String(), `"confirmed":false`) {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body.String())
	}
	// Kept on the server: a new session (another device) sees it closed too.
	cookie2, _ := e.login()
	rec = e.do(req{method: "GET", path: "/api/key-backup", cookie: cookie2})
	if !strings.Contains(rec.Body.String(), `"notice_dismissed":true`) {
		t.Fatalf("second session: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/key-backup/dismiss"}); rec.Code != 401 && rec.Code != 403 {
		t.Fatalf("anonymous: %d", rec.Code)
	}
}
