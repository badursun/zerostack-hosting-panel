// Package preview signs and verifies preview tokens (ADR-0010). The control plane issues a
// token for one site; origin, on the preview host, turns it into a host-only cookie and then
// serves that site for every path until the token expires.
package preview

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// TTL is how long a preview stays open in the browser (its cookie) and a thumbnail token lives.
const TTL = time.Hour

// LinkTTL is how long a link that opens a preview can be used; it works once (origin keeps the
// used ones), and the cookie it sets lasts TTL.
const LinkTTL = 2 * time.Minute

// CookieName is the preview cookie on the preview host.
const CookieName = "zs_preview"

// OpenPath is the prefix of the link that starts a preview.
const OpenPath = "/_zs/preview/"

// ThumbPath is the prefix of the live picture shown in the panel: ThumbPath + token + path.
const ThumbPath = "/_zs/thumb/"

// Token purposes keep preview links and thumbnail tokens from being interchangeable.
const (
	PurposePreview = "preview" // the link that opens a preview
	PurposeThumb   = "thumb"
	PurposeCookie  = "cookie" // the preview cookie origin sets after a link was opened
	// A site agent's draft (ADR-0028): its link and its cookie name the draft as well.
	PurposeDraft       = "draft"
	PurposeDraftCookie = "draftcookie"
)

func mac(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// oneTime: the links that open a preview work once (the origin keeps the used ones). They carry a
// random nonce, so two links asked for in the same second differ and both open.
func oneTime(purpose string) bool { return purpose == PurposePreview || purpose == PurposeDraft }

func nonce() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func validNonce(n string) bool {
	if len(n) != 11 {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(n)
	return err == nil
}

// Sign returns a token for site and purpose valid until exp.
func Sign(key []byte, site, purpose string, exp time.Time) string {
	payload := purpose + "." + site + "." + strconv.FormatInt(exp.Unix(), 10)
	if oneTime(purpose) {
		payload += "." + nonce()
	}
	return payload + "." + mac(key, payload)
}

// Verify checks a token for purpose and returns its site and expiry.
func Verify(key []byte, token, purpose string, now time.Time) (string, time.Time, bool) {
	if len(key) == 0 || len(token) > 200 || purpose == "" {
		return "", time.Time{}, false
	}
	parts := strings.Split(token, ".")
	want := 4
	if oneTime(purpose) {
		want = 5
	}
	if len(parts) != want || parts[0] != purpose || !content.ValidSiteID(parts[1]) || want == 5 && !validNonce(parts[3]) {
		return "", time.Time{}, false
	}
	sec, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		return "", time.Time{}, false
	}
	exp := time.Unix(sec, 0)
	sig := mac(key, strings.Join(parts[:want-1], "."))
	if !hmac.Equal([]byte(sig), []byte(parts[want-1])) || !now.Before(exp) {
		return "", time.Time{}, false
	}
	return parts[1], exp, true
}

// SignDraft returns a token for one draft of a site, for purpose, valid until exp.
func SignDraft(key []byte, site, draft, purpose string, exp time.Time) string {
	payload := purpose + "." + site + "." + draft + "." + strconv.FormatInt(exp.Unix(), 10)
	if oneTime(purpose) {
		payload += "." + nonce()
	}
	return payload + "." + mac(key, payload)
}

// VerifyDraft checks a draft token for purpose and returns its site, draft and expiry.
func VerifyDraft(key []byte, token, purpose string, now time.Time) (site, draft string, exp time.Time, ok bool) {
	if len(key) == 0 || len(token) > 200 || purpose == "" {
		return "", "", time.Time{}, false
	}
	parts := strings.Split(token, ".")
	want := 5
	if oneTime(purpose) {
		want = 6
	}
	if len(parts) != want || parts[0] != purpose || !content.ValidSiteID(parts[1]) || !content.ValidDraftID(parts[2]) || want == 6 && !validNonce(parts[4]) {
		return "", "", time.Time{}, false
	}
	sec, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return "", "", time.Time{}, false
	}
	exp = time.Unix(sec, 0)
	sig := mac(key, strings.Join(parts[:want-1], "."))
	if !hmac.Equal([]byte(sig), []byte(parts[want-1])) || !now.Before(exp) {
		return "", "", time.Time{}, false
	}
	return parts[1], parts[2], exp, true
}
