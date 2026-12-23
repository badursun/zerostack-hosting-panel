// Package secrets encrypts settings such as SMTP passwords and API keys at rest with
// XChaCha20-Poly1305 under ZEROSTACK_SECRET_KEY. The key never enters the database or backups.
package secrets

import (
	"context"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// KeySize is the length of ZEROSTACK_SECRET_KEY after base64 decoding.
const KeySize = 32

// ErrNotFound means no secret is stored under the name.
var ErrNotFound = errors.New("secret not set")

// ErrOtherKey means the secret was stored under another key (a lost or replaced key): it cannot
// be read and has to be entered again. It also matches ErrNotFound, so every reader treats it
// as a secret that is not set instead of failing.
var ErrOtherKey = fmt.Errorf("secret stored under another key: %w", ErrNotFound)

// ParseKey decodes a base64 (standard or URL, padded or not) 32-byte key.
func ParseKey(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			if len(b) != KeySize {
				return nil, fmt.Errorf("ZEROSTACK_SECRET_KEY must decode to %d bytes, got %d (generate one with `zerostack admin gen-key`)", KeySize, len(b))
			}
			return b, nil
		}
	}
	return nil, errors.New("ZEROSTACK_SECRET_KEY is not valid base64 (generate one with `zerostack admin gen-key`)")
}

// GenerateKey returns a new random key, base64-encoded.
func GenerateKey() string {
	b := make([]byte, KeySize)
	rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// Derive returns a purpose-specific subkey, so the master key is never used directly for
// more than one thing (secrets, CSRF tokens, backups).
func Derive(master []byte, purpose string) []byte {
	k, err := hkdf.Key(sha256.New, master, nil, "zerostack/"+purpose, 32)
	if err != nil {
		panic(err)
	}
	return k
}

// KeyID identifies a master key without revealing it (shown to operators to verify the
// key they stored offline).
func KeyID(master []byte) string {
	sum := sha256.Sum256(Derive(master, "key-id"))
	return hex.EncodeToString(sum[:6])
}

// Box encrypts and stores secrets in the `secrets` table.
type Box struct {
	key   []byte
	keyID string
	w, r  *sql.DB
}

// NewBox creates a Box for the master key.
func NewBox(master []byte, w, r *sql.DB) *Box {
	return &Box{key: Derive(master, "secrets"), keyID: KeyID(master), w: w, r: r}
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// Set encrypts value under name (the name is bound as associated data).
func (b *Box) Set(ctx context.Context, name, value string) error {
	return b.setWith(ctx, b.w, name, value)
}

// SetTx encrypts and writes value inside the caller's transaction, so the secret and the
// settings row it belongs to commit or roll back together.
func (b *Box) SetTx(ctx context.Context, tx *sql.Tx, name, value string) error {
	return b.setWith(ctx, tx, name, value)
}

func (b *Box) setWith(ctx context.Context, q execer, name, value string) error {
	aead, err := chacha20poly1305.NewX(b.key)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	rand.Read(nonce)
	ct := aead.Seal(nil, nonce, []byte(value), []byte(name))
	_, err = q.ExecContext(ctx, `INSERT INTO secrets (name, key_id, nonce, ciphertext, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET key_id = excluded.key_id, nonce = excluded.nonce, ciphertext = excluded.ciphertext, updated_at = excluded.updated_at`,
		name, b.keyID, nonce, ct, time.Now().UnixMilli())
	return err
}

// Get decrypts the secret stored under name.
func (b *Box) Get(ctx context.Context, name string) (string, error) {
	return b.getWith(ctx, b.r, name)
}

// GetTx decrypts the secret stored under name through the caller's transaction.
func (b *Box) GetTx(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	return b.getWith(ctx, tx, name)
}

func (b *Box) getWith(ctx context.Context, q rowQuerier, name string) (string, error) {
	var keyID string
	var nonce, ct []byte
	err := q.QueryRowContext(ctx, `SELECT key_id, nonce, ciphertext FROM secrets WHERE name = ?`, name).Scan(&keyID, &nonce, &ct)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if keyID != b.keyID {
		return "", fmt.Errorf("%w: secret %q was encrypted with key %s; the configured key is %s", ErrOtherKey, name, keyID, b.keyID)
	}
	aead, err := chacha20poly1305.NewX(b.key)
	if err != nil {
		return "", err
	}
	pt, err := aead.Open(nil, nonce, ct, []byte(name))
	if err != nil {
		return "", fmt.Errorf("secret %q could not be decrypted", name)
	}
	return string(pt), nil
}

// Hint returns a masked form for display: "••••" plus the last 4 characters of long values.
func Hint(value string) string {
	if len(value) < 12 {
		return "••••"
	}
	return "••••" + value[len(value)-4:]
}

// Revision returns an opaque token that changes whenever the secret row is written. It is
// derived from the row's random nonce (or the constant "none" when absent), never from the
// secret value, so it can be part of a version sent to a client without leaking the secret.
func (b *Box) Revision(ctx context.Context, name string) (string, error) {
	return b.revisionWith(ctx, b.r, name)
}

// RevisionTx is Revision through the caller's transaction.
func (b *Box) RevisionTx(ctx context.Context, tx *sql.Tx, name string) (string, error) {
	return b.revisionWith(ctx, tx, name)
}

func (b *Box) revisionWith(ctx context.Context, q rowQuerier, name string) (string, error) {
	var keyID string
	var nonce []byte
	err := q.QueryRowContext(ctx, `SELECT key_id, nonce FROM secrets WHERE name = ?`, name).Scan(&keyID, &nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return "none", nil
	}
	if err != nil {
		return "", err
	}
	h := sha256.New()
	h.Write([]byte("zerostack/secret-revision\x00"))
	h.Write([]byte(name))
	h.Write([]byte{0})
	h.Write([]byte(keyID))
	h.Write([]byte{0})
	h.Write(nonce)
	return hex.EncodeToString(h.Sum(nil)[:16]), nil
}

// Delete removes a secret.
func (b *Box) Delete(ctx context.Context, name string) error {
	_, err := b.w.ExecContext(ctx, `DELETE FROM secrets WHERE name = ?`, name)
	return err
}

// DeleteTx removes a secret inside the caller's transaction.
func (b *Box) DeleteTx(ctx context.Context, tx *sql.Tx, name string) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM secrets WHERE name = ?`, name)
	return err
}

// RotateResult counts the secrets a key change touched.
type RotateResult struct {
	Secrets int // re-encrypted under the new key
	Already int // already under the new key (an earlier, interrupted run)
}

// RotateTx re-encrypts every stored secret from the old master key to the new one inside the
// caller's transaction. A secret already under the new key is left as it is; one under any
// other key stops the rotation, so nothing is half-changed. With dryRun every secret is opened
// and nothing is written.
func RotateTx(ctx context.Context, tx *sql.Tx, oldMaster, newMaster []byte, dryRun bool) (RotateResult, error) {
	from, to := NewBox(oldMaster, nil, nil), NewBox(newMaster, nil, nil)
	var res RotateResult
	rows, err := tx.QueryContext(ctx, `SELECT name, key_id FROM secrets ORDER BY name`)
	if err != nil {
		return res, err
	}
	type entry struct{ name, keyID string }
	var list []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.name, &e.keyID); err != nil {
			rows.Close()
			return res, err
		}
		list = append(list, e)
	}
	if err := rows.Close(); err != nil {
		return res, err
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	for _, e := range list {
		switch e.keyID {
		case to.keyID:
			if _, err := to.GetTx(ctx, tx, e.name); err != nil {
				return res, err
			}
			res.Already++
			continue
		case from.keyID:
		default:
			return res, fmt.Errorf("secret %q was encrypted with key %s, which is neither the configured key %s nor the new key %s", e.name, e.keyID, from.keyID, to.keyID)
		}
		value, err := from.GetTx(ctx, tx, e.name)
		if err != nil {
			return res, err
		}
		res.Secrets++
		if dryRun {
			continue
		}
		if err := to.SetTx(ctx, tx, e.name, value); err != nil {
			return res, err
		}
	}
	return res, nil
}

// Unreadable is a stored secret saved under another key; only its name and key ID, never a value.
type Unreadable struct {
	Name  string `json:"name"`
	KeyID string `json:"key_id"`
}

// Unreadable lists the secrets stored under another key than the configured one.
func (b *Box) Unreadable(ctx context.Context) ([]Unreadable, error) {
	rows, err := b.r.QueryContext(ctx, `SELECT name, key_id FROM secrets WHERE key_id <> ? ORDER BY name`, b.keyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Unreadable{}
	for rows.Next() {
		var u Unreadable
		if err := rows.Scan(&u.Name, &u.KeyID); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
