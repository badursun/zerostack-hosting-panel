package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

type rotateFixture struct {
	dir            string
	oldKey, newKey string
}

func newRotateFixture(t *testing.T) rotateFixture {
	t.Helper()
	ctx := context.Background()
	f := rotateFixture{dir: t.TempDir(), oldKey: secrets.GenerateKey(), newKey: secrets.GenerateKey()}
	t.Setenv("ZEROSTACK_DATA_DIR", f.dir)
	t.Setenv("ZEROSTACK_SECRET_KEY", f.oldKey)
	old, _ := secrets.ParseKey(f.oldKey)
	d, err := db.Open(ctx, control.DBPath(f.dir))
	if err != nil {
		t.Fatal(err)
	}
	box := secrets.NewBox(old, d.W, d.R)
	for name, v := range map[string]string{"smtp.password": "canary-smtp", "s3.secret_key": "canary-s3", "auth.totp": "CANARYTOTPSECRET"} {
		if err := box.Set(ctx, name, v); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.W.ExecContext(ctx, `INSERT INTO sessions (id_hash, created_at, last_seen_at, expires_at, ip, user_agent) VALUES (x'01', 1, 1, 9999999999999, '', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1)`, control.KeyBackupSettingKey, secrets.KeyID(old)); err != nil {
		t.Fatal(err)
	}
	d.Close()
	store, err := forms.Open(ctx, control.FormsDBPath(f.dir))
	if err != nil {
		t.Fatal(err)
	}
	enc := sealFields(t, old, "s_a", `[{"name":"message","value":"hello canary"}]`)
	if _, err := store.W.ExecContext(ctx, `INSERT INTO form_messages (site_id, received_at, state, reason, page, fields_enc, size, ip_hash, attempts, next_at, sent_at, last_error, text_hash)
		VALUES ('s_a', 1, 'waiting', '', '', ?, 10, '', 0, 0, NULL, '', '')`, enc); err != nil {
		t.Fatal(err)
	}
	store.Close()
	return f
}

// sealFields encrypts form fields the way the forms service stores them.
func sealFields(t *testing.T, master []byte, site, raw string) []byte {
	t.Helper()
	aead, err := chacha20poly1305.NewX(secrets.Derive(master, "forms-fields"))
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	return aead.Seal(nonce, nonce, []byte(raw), []byte(site))
}

func openFields(master, enc []byte, site string) error {
	aead, err := chacha20poly1305.NewX(secrets.Derive(master, "forms-fields"))
	if err != nil {
		return err
	}
	_, err = aead.Open(nil, enc[:aead.NonceSize()], enc[aead.NonceSize():], []byte(site))
	return err
}

func (f rotateFixture) run(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := adminRotateKey(args, strings.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

// state reports under which key each secret and the form message are, and what else rotation touches.
func (f rotateFixture) state(t *testing.T) (secretKeys map[string]string, messageKey string, sessions int, confirmed bool, audits int) {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(f.dir))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	secretKeys = map[string]string{}
	rows, _ := d.R.QueryContext(ctx, `SELECT name, key_id FROM secrets`)
	for rows.Next() {
		var n, k string
		rows.Scan(&n, &k)
		secretKeys[n] = k
	}
	rows.Close()
	d.R.QueryRowContext(ctx, `SELECT count(*) FROM sessions`).Scan(&sessions)
	var n int
	d.R.QueryRowContext(ctx, `SELECT count(*) FROM settings WHERE key = ?`, control.KeyBackupSettingKey).Scan(&n)
	confirmed = n == 1
	d.R.QueryRowContext(ctx, `SELECT count(*) FROM audit_log WHERE action = 'secrets.rotate_key'`).Scan(&audits)
	store, err := forms.Open(ctx, control.FormsDBPath(f.dir))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var enc []byte
	store.R.QueryRowContext(ctx, `SELECT fields_enc FROM form_messages LIMIT 1`).Scan(&enc)
	for _, k := range []string{f.oldKey, f.newKey} {
		raw, _ := secrets.ParseKey(k)
		if openFields(raw, enc, "s_a") == nil {
			messageKey = secrets.KeyID(raw)
		}
	}
	return
}

func keyIDOf(t *testing.T, k string) string {
	raw, err := secrets.ParseKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return secrets.KeyID(raw)
}

func TestAdminRotateKey(t *testing.T) {
	t.Run("rotates every secret and form message", func(t *testing.T) {
		f := newRotateFixture(t)
		code, out, errOut := f.run(t, f.newKey+"\n")
		if code != 0 {
			t.Fatalf("rotate: %d %s", code, errOut)
		}
		oldID, newID := keyIDOf(t, f.oldKey), keyIDOf(t, f.newKey)
		for _, want := range []string{oldID, newID, "secrets: 3 re-encrypted", "form messages: 1 re-encrypted", "Take a backup now", "open only with the old key"} {
			if !strings.Contains(out, want) {
				t.Fatalf("output lacks %q:\n%s", want, out)
			}
		}
		keys, msg, sessions, confirmed, audits := f.state(t)
		for name, id := range keys {
			if id != newID {
				t.Fatalf("%s still under %s", name, id)
			}
		}
		if msg != newID || sessions != 0 || confirmed || audits != 1 {
			t.Fatalf("after rotation: message %s, sessions %d, confirmed %v, audits %d", msg, sessions, confirmed, audits)
		}
		newRaw, _ := secrets.ParseKey(f.newKey)
		d, _ := db.Open(context.Background(), control.DBPath(f.dir))
		v, err := secrets.NewBox(newRaw, d.W, d.R).Get(context.Background(), "smtp.password")
		// The two-factor secret is a stored secret too: after the rotation the second sign-in
		// step still works.
		totp, terr := secrets.NewBox(newRaw, d.W, d.R).Get(context.Background(), "auth.totp")
		d.Close()
		if err != nil || v != "canary-smtp" || terr != nil || totp != "CANARYTOTPSECRET" {
			t.Fatalf("new key reads %q %v, totp %q %v", v, err, totp, terr)
		}
	})

	t.Run("dry run changes nothing", func(t *testing.T) {
		f := newRotateFixture(t)
		code, out, errOut := f.run(t, f.newKey+"\n", "--dry-run")
		if code != 0 || !strings.Contains(out, "dry run") || !strings.Contains(out, "secrets: 3 re-encrypted") {
			t.Fatalf("dry run: %d %s %s", code, out, errOut)
		}
		keys, msg, sessions, confirmed, audits := f.state(t)
		oldID := keyIDOf(t, f.oldKey)
		for name, id := range keys {
			if id != oldID {
				t.Fatalf("dry run changed %s", name)
			}
		}
		if msg != oldID || sessions != 1 || !confirmed || audits != 0 {
			t.Fatalf("dry run changed state: message %s, sessions %d, confirmed %v, audits %d", msg, sessions, confirmed, audits)
		}
	})

	t.Run("a failure in the control database changes nothing there and a second run completes", func(t *testing.T) {
		f := newRotateFixture(t)
		rotateKeyHook = func(stage string) error {
			if stage == "secrets-done" {
				return errors.New("simulated crash")
			}
			return nil
		}
		code, _, errOut := f.run(t, f.newKey+"\n")
		rotateKeyHook = nil
		if code == 0 || !strings.Contains(errOut, "run the same command again") {
			t.Fatalf("failed run: %d %s", code, errOut)
		}
		keys, msg, sessions, confirmed, _ := f.state(t)
		oldID, newID := keyIDOf(t, f.oldKey), keyIDOf(t, f.newKey)
		for name, id := range keys {
			if id != oldID {
				t.Fatalf("%s changed although its transaction failed", name)
			}
		}
		if msg != newID || sessions != 1 || !confirmed {
			t.Fatalf("after the failure: message %s, sessions %d, confirmed %v", msg, sessions, confirmed)
		}
		code, out, errOut := f.run(t, f.newKey+"\n")
		if code != 0 || !strings.Contains(out, "form messages: 0 re-encrypted, 1 already under the new key") {
			t.Fatalf("second run: %d %s %s", code, out, errOut)
		}
		keys, msg, _, _, _ = f.state(t)
		for name, id := range keys {
			if id != newID || msg != newID {
				t.Fatalf("%s not completed by the second run", name)
			}
		}
	})

	t.Run("refuses while control runs, without a new key, or with the same key", func(t *testing.T) {
		f := newRotateFixture(t)
		if code, _, errOut := f.run(t, ""); code == 0 || !strings.Contains(errOut, "admin gen-key") {
			t.Fatalf("no key: %d %s", code, errOut)
		}
		if code, _, errOut := f.run(t, f.oldKey+"\n"); code == 0 || !strings.Contains(errOut, "is the configured key") {
			t.Fatalf("same key: %d %s", code, errOut)
		}
		if code, _, _ := f.run(t, "not-a-key\n"); code == 0 {
			t.Fatal("invalid key accepted")
		}
		ctx := context.Background()
		d, _ := db.Open(ctx, control.DBPath(f.dir))
		d.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, 'x', ?)`, control.ControlLeaseKey, time.Now().UnixMilli())
		d.Close()
		if code, _, errOut := f.run(t, f.newKey+"\n"); code == 0 || !strings.Contains(errOut, "control is running") {
			t.Fatalf("running control: %d %s", code, errOut)
		}
		keys, _, _, _, _ := f.state(t)
		for name, id := range keys {
			if id != keyIDOf(t, f.oldKey) {
				t.Fatalf("%s changed by a refused run", name)
			}
		}
	})
}
