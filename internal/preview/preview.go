// Package preview signs and verifies preview tokens (ADR-0010). The control plane issues a
// token for one site; origin, on the preview host, turns it into a host-only cookie and then
// serves that site for every path until the token expires.
package preview

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// TTL is how long a preview link and its cookie stay valid.
const TTL = time.Hour

// CookieName is the preview cookie on the preview host.
const CookieName = "zs_preview"

// OpenPath is the prefix of the link that starts a preview.
const OpenPath = "/_zs/preview/"

// ThumbPath is the prefix of the live picture shown in the panel: ThumbPath + token + path.
const ThumbPath = "/_zs/thumb/"

func mac(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// Sign returns a token for site valid until exp.
func Sign(key []byte, site string, exp time.Time) string {
	payload := site + "." + strconv.FormatInt(exp.Unix(), 10)
	return payload + "." + mac(key, payload)
}

// Verify checks a token and returns its site and expiry.
func Verify(key []byte, token string, now time.Time) (string, time.Time, bool) {
	if len(key) == 0 || len(token) > 200 {
		return "", time.Time{}, false
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || !content.ValidSiteID(parts[0]) {
		return "", time.Time{}, false
	}
	sec, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return "", time.Time{}, false
	}
	exp := time.Unix(sec, 0)
	want := mac(key, parts[0]+"."+parts[1])
	if !hmac.Equal([]byte(want), []byte(parts[2])) || !now.Before(exp) {
		return "", time.Time{}, false
	}
	return parts[0], exp, true
}
