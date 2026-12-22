package secrets

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

func TestBoxRoundTripBindingAndKeyMismatch(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "z.db")
	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	key, _ := ParseKey(GenerateKey())
	box := NewBox(key, d.W, d.R)
	if err := box.Set(ctx, "smtp.password", "canary-smtp-password"); err != nil {
		t.Fatal(err)
	}
	if v, err := box.Get(ctx, "smtp.password"); err != nil || v != "canary-smtp-password" {
		t.Fatalf("get: %q %v", v, err)
	}
	if _, err := box.Get(ctx, "missing"); err != ErrNotFound {
		t.Fatalf("missing: %v", err)
	}
	// Ciphertext moved under another name must not decrypt (associated data).
	d.W.ExecContext(ctx, `INSERT INTO secrets SELECT 'resend.key', key_id, nonce, ciphertext, updated_at FROM secrets WHERE name = 'smtp.password'`)
	if _, err := box.Get(ctx, "resend.key"); err == nil {
		t.Fatal("ciphertext swapped between names decrypted")
	}
	other, _ := ParseKey(GenerateKey())
	if _, err := NewBox(other, d.W, d.R).Get(ctx, "smtp.password"); err == nil {
		t.Fatal("wrong key decrypted")
	}
	raw, _ := os.ReadFile(path)
	wal, _ := os.ReadFile(path + "-wal")
	if bytes.Contains(raw, []byte("canary-smtp")) || bytes.Contains(wal, []byte("canary-smtp")) {
		t.Fatal("plaintext secret found in database files")
	}
}

func TestParseKey(t *testing.T) {
	if _, err := ParseKey("short"); err == nil {
		t.Fatal("accepted invalid key")
	}
	if _, err := ParseKey("c2hvcnQ="); err == nil {
		t.Fatal("accepted 5-byte key")
	}
	if Hint("re_1234567890abcd") != "••••abcd" || Hint("short") != "••••" {
		t.Fatal("hint")
	}
}

func TestRevisionFollowsNonceNotSecretValue(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "z.db")
	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	key, _ := ParseKey(GenerateKey())
	box := NewBox(key, d.W, d.R)
	rev, err := box.Revision(ctx, "smtp.password")
	if err != nil || rev != "none" {
		t.Fatalf("missing revision = %q, %v", rev, err)
	}
	if err := box.Set(ctx, "smtp.password", "secret-one-123"); err != nil {
		t.Fatal(err)
	}
	first, _ := box.Revision(ctx, "smtp.password")
	if first == "none" || first == "" {
		t.Fatalf("first revision = %q", first)
	}
	// Rewriting the same value changes the nonce and therefore the revision (that is allowed).
	if err := box.Set(ctx, "smtp.password", "secret-one-123"); err != nil {
		t.Fatal(err)
	}
	second, _ := box.Revision(ctx, "smtp.password")
	if second == first {
		t.Fatal("rewriting the secret did not change the revision")
	}
	// Two different secret values encrypted with the same nonce (and key) have the same
	// revision: the token never depends on the secret value or its ciphertext.
	nonce := make([]byte, 24)
	keyID := box.keyID
	aead, err := chacha20poly1305.NewX(box.key)
	if err != nil {
		t.Fatal(err)
	}
	for i, secret := range []string{"value-A", "value-B"} {
		ct := aead.Seal(nil, nonce, []byte(secret), []byte("probe"))
		if _, err := d.W.ExecContext(ctx, `INSERT INTO secrets (name, key_id, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(name) DO UPDATE SET key_id = excluded.key_id, nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`, "probe", keyID, nonce, ct, i); err != nil {
			t.Fatal(err)
		}
		got, err := box.Revision(ctx, "probe")
		if err != nil || i > 0 && got != first && got == "" {
			t.Fatalf("probe revision: %q %v", got, err)
		}
		if i == 0 {
			first = got
		} else if got != first {
			t.Fatalf("different secret values with same nonce changed the revision: %q -> %q", first, got)
		}
	}
}
