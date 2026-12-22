package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"sync"
	"time"
)

// SetupToken is a one-time token that allows creating the administrator from the browser
// when no administrator exists. It lives only in memory and is printed to the log.
type SetupToken struct {
	mu      sync.Mutex
	token   string
	expires time.Time
	now     func() time.Time
}

// NewSetupToken generates a token valid for ttl.
func NewSetupToken(ttl time.Duration) *SetupToken {
	b := make([]byte, 24)
	rand.Read(b)
	return &SetupToken{token: base64.RawURLEncoding.EncodeToString(b), expires: time.Now().Add(ttl), now: time.Now}
}

// Value returns the token (for printing once at startup).
func (s *SetupToken) Value() string { return s.token }

// ExpiresAt returns when the token stops being accepted.
func (s *SetupToken) ExpiresAt() time.Time { return s.expires }

// Consume checks and invalidates the token.
func (s *SetupToken) Consume(t string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token == "" || s.now().After(s.expires) || subtle.ConstantTimeCompare([]byte(s.token), []byte(t)) != 1 {
		return false
	}
	s.token = ""
	return true
}

// Active reports whether the token can still be used.
func (s *SetupToken) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.token != "" && s.now().Before(s.expires)
}
