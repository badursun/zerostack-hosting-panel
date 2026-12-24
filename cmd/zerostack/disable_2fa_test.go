package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// The way back in when the app and the recovery codes are lost: no key needed, everything of the
// second step goes, every session ends, and the audit log says so.
func TestAdminDisable2FA(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("ZEROSTACK_DATA_DIR", dir)
	key, _ := secrets.ParseKey(secrets.GenerateKey())
	d, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(d.W, d.R, nil, 0, 0)
	store.Params = auth.Params{Memory: 8 * 1024, Time: 1, Threads: 1}
	if err := store.CreateAdmin(ctx, "admin", "a long enough password"); err != nil {
		t.Fatal(err)
	}
	tx, _ := d.W.BeginTx(ctx, nil)
	if err := secrets.NewBox(key, d.W, d.R).SetTx(ctx, tx, "auth.totp", auth.NewTOTPSecret()); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableTwoFactorTx(ctx, tx, 1, auth.NewRecoveryCodes(3)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO sessions (id_hash, created_at, last_seen_at, expires_at, ip, user_agent) VALUES (x'01', 1, 1, 9999999999999, '', '')`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	d.Close()

	var out, errOut bytes.Buffer
	if code := admin([]string{"disable-2fa"}, nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "turned off") {
		t.Fatalf("exit %d: %s %s", code, out.String(), errOut.String())
	}
	d, err = db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var on, left, sessions, audits int
	if err := d.R.QueryRow(`SELECT (SELECT totp_enabled_at FROM admin), (SELECT count(*) FROM secrets WHERE name LIKE 'auth.totp%') + (SELECT count(*) FROM totp_recovery),
		(SELECT count(*) FROM sessions), (SELECT count(*) FROM audit_log WHERE action = 'auth.2fa_disable' AND actor = 'cli')`).Scan(&on, &left, &sessions, &audits); err != nil {
		t.Fatal(err)
	}
	if on != 0 || left != 0 || sessions != 0 || audits != 1 {
		t.Fatalf("after: on %d, left %d, sessions %d, audits %d", on, left, sessions, audits)
	}
	out.Reset()
	if code := admin([]string{"disable-2fa"}, nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "already off") {
		t.Fatalf("second run %d: %s", code, out.String())
	}
}
