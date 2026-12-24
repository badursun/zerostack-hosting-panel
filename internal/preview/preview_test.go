package preview

import (
	"strings"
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

// Two links for the same site in the same second differ, so each opens once.
func TestOneTimeLinksDiffer(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	exp := time.Now().Add(LinkTTL).Truncate(time.Second)
	a, b := Sign(key, "s_aaaaaaaaaaaaaaaaaaaa", PurposePreview, exp), Sign(key, "s_aaaaaaaaaaaaaaaaaaaa", PurposePreview, exp)
	if a == b {
		t.Fatal("two preview links are the same")
	}
	for _, tok := range []string{a, b} {
		if site, _, ok := Verify(key, tok, PurposePreview, time.Now()); !ok || site != "s_aaaaaaaaaaaaaaaaaaaa" {
			t.Fatalf("verify %s: %v", tok, ok)
		}
	}
	d1, d2 := SignDraft(key, "s_aaaaaaaaaaaaaaaaaaaa", "d_aaaaaaaaaaaaaaaaaaaa", PurposeDraft, exp), SignDraft(key, "s_aaaaaaaaaaaaaaaaaaaa", "d_aaaaaaaaaaaaaaaaaaaa", PurposeDraft, exp)
	if d1 == d2 {
		t.Fatal("two draft links are the same")
	}
	if _, _, _, ok := VerifyDraft(key, d1, PurposeDraft, time.Now()); !ok {
		t.Fatal("draft link does not verify")
	}
	// The nonce is signed: changing it breaks the link.
	parts := strings.Split(a, ".")
	parts[3] = "AAAAAAAAAAA"
	if _, _, ok := Verify(key, strings.Join(parts, "."), PurposePreview, time.Now()); ok {
		t.Fatal("a changed nonce verified")
	}
	// Cookies and thumbnails stay as they were (no nonce).
	if c := Sign(key, "s_aaaaaaaaaaaaaaaaaaaa", PurposeCookie, exp); strings.Count(c, ".") != 3 {
		t.Fatalf("cookie token: %s", c)
	}
}
