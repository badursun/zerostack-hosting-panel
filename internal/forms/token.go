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

// tokenCheck is the result of verifying a submission token. Renewed is set when the
// signature is right for the site but the token cannot be used (used, too old, pre-restart);
// the answer then carries this next token with the same "since".
type tokenCheck struct {
	OK      bool
	Issued  int64
	Since   int64
	Renewed string
}

func (s *Service) mintToken(site string, issued, since int64) string {
	rnd := make([]byte, 16)
	if _, err := rand.Read(rnd); err != nil {
		panic(err)
	}
	rndStr := base64.RawURLEncoding.EncodeToString(rnd)
	msg := site + "|" + strconv.FormatInt(issued, 10) + "|" + strconv.FormatInt(since, 10) + "|" + rndStr
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte(msg))
	sig := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	return tokenVersion + "." + strconv.FormatInt(issued, 10) + "." + strconv.FormatInt(since, 10) + "." + rndStr + "." + sig
}

// IssueToken creates a v1 token bound to site with issued == since == now.
func (s *Service) IssueToken(site string) string {
	now := s.now().UnixMilli()
	return s.mintToken(site, now, now)
}

func (s *Service) renewToken(site string, since int64) string {
	return s.mintToken(site, s.now().UnixMilli(), since)
}

func (s *Service) tokenSignature(site, issued, since, rndStr, sig string) bool {
	msg := site + "|" + issued + "|" + since + "|" + rndStr
	mac := hmac.New(sha256.New, s.tokenKey)
	mac.Write([]byte(msg))
	expected := mac.Sum(nil)
	// One spelling only: the decoder would skip line breaks and ignore unused bits.
	if strings.ContainsAny(sig, "\r\n") {
		return false
	}
	got, err := base64.RawURLEncoding.Strict().DecodeString(sig)
	if err != nil || len(got) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare(got, expected) == 1
}

// ConsumeToken verifies a token for site and marks it used. A token whose signature is right
// but that is used, older than 24 h or from before this process started is refused with a
// renewed token that keeps the original "since". Forged or other-site tokens get no renewal.
func (s *Service) ConsumeToken(site, token string) tokenCheck {
	if token == "" {
		return tokenCheck{}
	}
	parts := strings.Split(token, ".")
	if len(parts) != 5 || parts[0] != tokenVersion {
		return tokenCheck{}
	}
	issued, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || issued <= 0 {
		return tokenCheck{}
	}
	since, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil || since <= 0 {
		return tokenCheck{}
	}
	rnd, err := base64.RawURLEncoding.Strict().DecodeString(parts[3])
	if err != nil || len(rnd) != 16 {
		return tokenCheck{}
	}
	if !s.tokenSignature(site, parts[1], parts[2], parts[3], parts[4]) {
		return tokenCheck{}
	}
	now := s.now().UnixMilli()
	if since > issued+5000 || issued > now+5000 {
		return tokenCheck{}
	}
	expiry := issued + tokenLifetime.Milliseconds()
	if issued < s.startedAt || now-issued > tokenLifetime.Milliseconds() {
		return tokenCheck{Renewed: s.renewToken(site, since)}
	}
	// A token is used once by its signed random part, whatever else differs in how it is written.
	key := site + "|" + parts[3]
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	if _, exists := s.tokens.used[key]; exists {
		return tokenCheck{Renewed: s.renewToken(site, since)}
	}
	s.tokens.used[key] = expiry
	s.tokens.order = append(s.tokens.order, usedToken{token: key, expiry: expiry})
	cut := 0
	for cut < len(s.tokens.order) && (s.tokens.order[cut].expiry <= now || len(s.tokens.used) > maxUsedTokens) {
		delete(s.tokens.used, s.tokens.order[cut].token)
		cut++
	}
	if cut > 0 {
		s.tokens.order = append(s.tokens.order[:0], s.tokens.order[cut:]...)
	}
	return tokenCheck{OK: true, Issued: issued, Since: since}
}
