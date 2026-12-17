package secrets

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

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
