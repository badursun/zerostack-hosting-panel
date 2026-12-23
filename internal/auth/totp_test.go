package auth

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

// RFC 6238 appendix B, SHA-1 key "12345678901234567890", last six digits of each code.
func TestTOTPCodeMatchesTheRFC(t *testing.T) {
	secret := "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"
	for _, c := range []struct {
		unix int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1111111111, "050471"}, {1234567890, "005924"}, {2000000000, "279037"}, {20000000000, "353130"}} {
		got, err := TOTPCode(secret, TOTPStep(time.Unix(c.unix, 0)))
		if err != nil || got != c.want {
			t.Errorf("at %d: %q, %v; want %q", c.unix, got, err, c.want)
		}
	}
}

func TestVerifyTOTPAcceptsOneStepOfDriftAndNoReplay(t *testing.T) {
	secret := NewTOTPSecret()
	now := time.Unix(1_800_000_000, 0)
	cur := TOTPStep(now)
	code := func(step int64) string { c, _ := TOTPCode(secret, step); return c }

	for _, d := range []int64{-1, 0, 1} {
		step, ok := VerifyTOTP(secret, code(cur+d), now, 0)
		if !ok || step != cur+d {
			t.Errorf("drift %d: step %d ok %v", d, step, ok)
		}
	}
	for _, d := range []int64{-2, 2} {
		if _, ok := VerifyTOTP(secret, code(cur+d), now, 0); ok {
			t.Errorf("drift %d accepted", d)
		}
	}
	// The same code a second time, or an older one after a newer one, is refused.
	if _, ok := VerifyTOTP(secret, code(cur), now, cur); ok {
		t.Error("replayed code accepted")
	}
	if _, ok := VerifyTOTP(secret, code(cur-1), now, cur); ok {
		t.Error("older code accepted after a newer one")
	}
	// Spaces and a dash as apps show them are fine; letters or a wrong length are not.
	c := code(cur)
	if _, ok := VerifyTOTP(secret, c[:3]+" "+c[3:], now, 0); !ok {
		t.Error("code with a space refused")
	}
	for _, bad := range []string{"", "12345", "1234567", "12a456", strings.Repeat("0", 6)} {
		if bad == c {
			continue
		}
		if _, ok := VerifyTOTP(secret, bad, now, 0); ok {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestTOTPURI(t *testing.T) {
	got := TOTPURI("ZeroStack panel.example.com", "admin", "ABC")
	want := "otpauth://totp/ZeroStack%20panel.example.com:admin?algorithm=SHA1&digits=6&issuer=ZeroStack+panel.example.com&period=30&secret=ABC"
	if got != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestRecoveryCodes(t *testing.T) {
	codes := NewRecoveryCodes(RecoveryCodes)
	seen := map[string]bool{}
	for _, c := range codes {
		if len(c) != 11 || c[5] != '-' || strings.ContainsAny(c, "lo01") {
			t.Errorf("bad code %q", c)
		}
		if seen[c] {
			t.Errorf("duplicate %q", c)
		}
		seen[c] = true
	}
	c := codes[0]
	if !bytes.Equal(HashRecoveryCode(c), HashRecoveryCode(" "+strings.ToUpper(strings.ReplaceAll(c, "-", ""))+" ")) {
		t.Error("typed variant hashes differently")
	}
	if bytes.Equal(HashRecoveryCode(codes[0]), HashRecoveryCode(codes[1])) {
		t.Error("two codes hash alike")
	}
}
