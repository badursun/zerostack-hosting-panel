// Package update decides whether a published release may replace the running binary. A release
// is described by release.json, signed with Ed25519 by the project's owner. Nothing in it is
// looked at before the signature was checked, and the binary itself is only accepted when it has
// exactly the size and SHA-256 the signed description names (ADR-0006).
package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

//go:embed keys.txt
var embeddedKeys string

// Keys are the public keys this build trusts, by key ID.
type Keys map[string]ed25519.PublicKey

// KeyID names a public key: the first 16 hex digits of its SHA-256.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// ParseKeys reads "<key id> <base64 public key>" lines; # starts a comment.
func ParseKeys(text string) (Keys, error) {
	keys := Keys{}
	for n, line := range strings.Split(text, "\n") {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("keys line %d: want \"<id> <public key>\"", n+1)
		}
		raw, err := base64.StdEncoding.DecodeString(fields[1])
		if err != nil || len(raw) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("keys line %d: not an Ed25519 public key", n+1)
		}
		// The ID is derived, so that a key cannot stand under another one's name.
		if id := KeyID(raw); id != fields[0] {
			return nil, fmt.Errorf("keys line %d: the key has the id %s, not %s", n+1, id, fields[0])
		}
		keys[fields[0]] = raw
	}
	return keys, nil
}

// EmbeddedKeys are the keys compiled into this build.
func EmbeddedKeys() (Keys, error) { return ParseKeys(embeddedKeys) }

// ErrSignature means release.json was not signed by a key this build trusts.
var ErrSignature = errors.New("release description is not signed by a trusted key")

// The signed message starts with this line, so that a signature made for something else can never
// pass as one for a release.
const signedPrefix = "zerostack release description v1\n"

// Sign returns the contents of release.json.sig for the exact bytes of release.json.
func Sign(raw []byte, key ed25519.PrivateKey) []byte {
	sig := ed25519.Sign(key, append([]byte(signedPrefix), raw...))
	return []byte(KeyID(key.Public().(ed25519.PublicKey)) + " " + base64.StdEncoding.EncodeToString(sig) + "\n")
}

// verify checks sig (as Sign writes it) over raw.
func (k Keys) verify(raw, sig []byte) error {
	fields := strings.Fields(string(sig))
	if len(sig) > 1024 || len(fields) != 2 {
		return ErrSignature
	}
	pub, ok := k[fields[0]]
	if !ok {
		return ErrSignature
	}
	s, err := base64.StdEncoding.DecodeString(fields[1])
	if err != nil || !ed25519.Verify(pub, append([]byte(signedPrefix), raw...), s) {
		return ErrSignature
	}
	return nil
}
