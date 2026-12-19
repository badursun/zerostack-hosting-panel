package forms

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	tokenVersion  = "v1"
	tokenLifetime = 24 * time.Hour
	maxUsedTokens = 100000
)

type usedToken struct {
	token  string
	expiry int64
}

type tokenReplay struct {
	mu    sync.Mutex
	used  map[string]int64
	order []usedToken
}

// IssueToken creates a v1 token bound to site. Format:
// v1.<issued ms>.<random 16 bytes base64url>.<HMAC-SHA256 base64url>.
func (s *Service) IssueToken(site string) string {
	issued := s.now().UnixMilli()
	rnd := make([]byte, 16)
	if _, err := rand.Read(rnd); err != nil {
		panic(err)
	}
	rndStr := base64.RawURLEncoding.EncodeToString(rnd)
	msg := site + "|" + strconv.FormatInt(issued, 10) + "|" + rndStr
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte(msg))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return tokenVersion + "." + strconv.FormatInt(issued, 10) + "." + rndStr + "." + sig
}

func (s *Service) tokenSignature(site, issued, rndStr, sig string) bool {
	msg := site + "|" + issued + "|" + rndStr
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte(msg))
	expected := mac.Sum(nil)
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || len(got) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare(got, expected) == 1
}

// ConsumeToken verifies a token for site and marks it used. ok is false for missing,
// forged, another site's, old, future, pre-restart or already used tokens.
func (s *Service) ConsumeToken(site, token string) (issuedMs int64, ok bool) {
	if token == "" {
		return 0, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 4 || parts[0] != tokenVersion {
		return 0, false
	}
	issued, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || issued <= 0 {
		return 0, false
	}
	rnd, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(rnd) != 16 {
		return 0, false
	}
	if !s.tokenSignature(site, parts[1], parts[2], parts[3]) {
		return 0, false
	}
	now := s.now().UnixMilli()
	if issued < s.startedAt || issued > now+5000 {
		return 0, false
	}
	if now-issued > tokenLifetime.Milliseconds() {
		return 0, false
	}
	expiry := issued + tokenLifetime.Milliseconds()
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	if _, exists := s.tokens.used[token]; exists {
		return 0, false
	}
	s.tokens.used[token] = expiry
	s.tokens.order = append(s.tokens.order, usedToken{token: token, expiry: expiry})
	// Drop expired tokens from the front and enforce the bound.
	cut := 0
	for cut < len(s.tokens.order) && (s.tokens.order[cut].expiry <= now || len(s.tokens.used) > maxUsedTokens) {
		delete(s.tokens.used, s.tokens.order[cut].token)
		cut++
	}
	if cut > 0 {
		s.tokens.order = append(s.tokens.order[:0], s.tokens.order[cut:]...)
	}
	return issued, true
}
