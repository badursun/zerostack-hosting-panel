package preview

import (
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_800_000_000, 0)
	tok := Sign(key, "s_abc", now.Add(TTL))
	if site, exp, ok := Verify(key, tok, now); !ok || site != "s_abc" || !exp.Equal(now.Add(TTL)) {
		t.Fatalf("valid token refused: %v %v %v", site, exp, ok)
	}
	for name, bad := range map[string]string{
		"expired":     tok,
		"other site":  "s_xyz" + tok[len("s_abc"):],
		"later exp":   "s_abc.1900000000." + tok[len(tok)-24:],
		"garbage":     "x",
		"bad site id": "../x.1.abc",
	} {
		at := now
		if name == "expired" {
			at = now.Add(TTL + time.Second)
		}
		if _, _, ok := Verify(key, bad, at); ok {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, ok := Verify([]byte("another key 0123456789abcdef0123"), tok, now); ok {
		t.Error("token valid under another key")
	}
}
