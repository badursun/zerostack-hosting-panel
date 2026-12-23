package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Time-based one-time passwords (RFC 6238) for the administrator's second sign-in step: SHA-1,
// 6 digits, 30-second steps, which every authenticator app understands.
const (
	TOTPDigits     = 6
	TOTPPeriod     = 30
	TOTPSkew       = 1  // steps accepted before and after the current one (clock drift)
	totpSecretSize = 20 // 160 bits, the RFC 4226 recommendation
	RecoveryCodes  = 10
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random secret in base32, the form apps take when typed in.
func NewTOTPSecret() string {
	raw := make([]byte, totpSecretSize)
	rand.Read(raw)
	return b32.EncodeToString(raw)
}

// TOTPStep is the counter for a moment.
func TOTPStep(t time.Time) int64 { return t.Unix() / TOTPPeriod }

// TOTPCode computes the code of a base32 secret for one step.
func TOTPCode(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.TrimSpace(secret)))
	if err != nil {
		return "", fmt.Errorf("bad TOTP secret: %w", err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000), nil
}

// VerifyTOTP checks a code against the steps around now and returns the step it matched. A
// step at or before last (the last one used) is refused, so a code works only once.
func VerifyTOTP(secret, code string, now time.Time, last int64) (int64, bool) {
	code = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		if r == ' ' || r == '-' {
			return -1
		}
		return 'x'
	}, code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	cur := TOTPStep(now)
	matched, found := int64(0), 0
	for step := cur - TOTPSkew; step <= cur+TOTPSkew; step++ {
		want, err := TOTPCode(secret, step)
		if err != nil {
			return 0, false
		}
		// Every candidate is compared, so the time taken does not say which step matched.
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 && step > last {
			matched, found = step, 1
		}
	}
	return matched, found == 1
}

// TOTPURI is the otpauth:// address an app reads from the QR code.
func TOTPURI(issuer, account, secret string) string {
	label := url.PathEscape(issuer) + ":" + url.PathEscape(account)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(TOTPDigits))
	q.Set("period", fmt.Sprint(TOTPPeriod))
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// Recovery codes are ten random words of ten base32 letters (50 bits each), shown once and stored
// only as hashes. They are written as xxxxx-xxxxx; case, spaces and dashes do not matter.
const recoveryAlphabet = "abcdefghijkmnpqrstuvwxyz23456789" // no l, o, 0, 1

// NewRecoveryCodes returns n fresh codes.
func NewRecoveryCodes(n int) []string {
	out := make([]string, n)
	for i := range out {
		raw := make([]byte, 10)
		rand.Read(raw)
		var b strings.Builder
		for j, c := range raw {
			if j == 5 {
				b.WriteByte('-')
			}
			b.WriteByte(recoveryAlphabet[int(c)%len(recoveryAlphabet)])
		}
		out[i] = b.String()
	}
	return out
}

// NormalizeRecoveryCode reduces a typed code to its letters.
func NormalizeRecoveryCode(code string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, code)
}

// HashRecoveryCode is what is stored for a code.
func HashRecoveryCode(code string) []byte {
	sum := sha256.Sum256([]byte("zerostack-recovery\x00" + NormalizeRecoveryCode(code)))
	return sum[:]
}
