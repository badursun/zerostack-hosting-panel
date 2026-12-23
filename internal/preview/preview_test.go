package preview

import (
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	now := time.Unix(1_800_000_000, 0)
	tok := Sign(key, "s_abc", PurposePreview, now.Add(TTL))
	if site, exp, ok := Verify(key, tok, PurposePreview, now); !ok || site != "s_abc" || !exp.Equal(now.Add(TTL)) {
		t.Fatalf("valid token refused: %v %v %v", site, exp, ok)
	}
	for name, bad := range map[string]string{
		"expired":     tok,
		"other site":  "preview.s_xyz" + tok[len("preview.s_abc"):],
		"later exp":   "preview.s_abc.1900000000." + tok[len(tok)-24:],
		"garbage":     "x",
		"bad site id": "../x.1.abc",
	} {
		at := now
		if name == "expired" {
			at = now.Add(TTL + time.Second)
		}
		if _, _, ok := Verify(key, bad, PurposePreview, at); ok {
			t.Errorf("%s accepted", name)
		}
	}
	if _, _, ok := Verify([]byte("another key 0123456789abcdef0123"), tok, PurposePreview, now); ok {
		t.Error("token valid under another key")
	}
	thumb := Sign(key, "s_abc", PurposeThumb, now.Add(TTL))
	if _, _, ok := Verify(key, thumb, PurposePreview, now); ok {
		t.Error("thumbnail token accepted as a preview token")
	}
	if _, _, ok := Verify(key, tok, PurposeThumb, now); ok {
		t.Error("preview token accepted as a thumbnail token")
	}
}
