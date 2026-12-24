package origin

import (
	"encoding/hex"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func TestDraftPreview(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	key := []byte("0123456789abcdef0123456789abcdef")
	m := f.store.Manifest()
	m.PreviewHost, m.PreviewKey = "p.panel.example.com", hex.EncodeToString(key)
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)
	const draft = "d_0123456789abcdef0123"
	if err := f.store.WriteDraft(testsite.Alpha, draft, map[string][]byte{"/index.html": []byte("<h1>draft version</h1>")}); err != nil {
		t.Fatal(err)
	}
	open := func(token string) string {
		t.Helper()
		rec := f.do("GET", "p.panel.example.com", preview.OpenPath+token)
		if rec.Code != http.StatusFound {
			t.Fatalf("open: %d", rec.Code)
		}
		c := rec.Header().Get("Set-Cookie")
		if !strings.HasPrefix(c, preview.CookieName+"=draftcookie.") {
			t.Fatalf("cookie: %s", c)
		}
		return strings.TrimPrefix(strings.Split(c, ";")[0], preview.CookieName+"=")
	}
	cookie := open(preview.SignDraft(key, testsite.Alpha, draft, preview.PurposeDraft, time.Now().Add(time.Minute)))
	rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+cookie)
	if rec.Code != 200 || rec.Body.String() != "<h1>draft version</h1>" || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("draft preview: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	// The live site is not the draft.
	if rec := f.do("GET", testsite.AlphaHost, "/"); strings.Contains(rec.Body.String(), "draft version") {
		t.Fatal("live domain serves the draft")
	}
	// A changed draft is read again.
	if err := f.store.WriteDraft(testsite.Alpha, draft, map[string][]byte{"/index.html": []byte("<h1>second</h1>")}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+cookie); rec.Body.String() != "<h1>second</h1>" {
		t.Fatalf("changed draft: %q", rec.Body.String())
	}
	// A draft token cannot name another site's draft, a draft cookie is no site cookie, and a
	// draft that is gone shows nothing.
	forged := preview.SignDraft([]byte("another key 0123456789abcdef0123"), testsite.Alpha, draft, preview.PurposeDraftCookie, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+forged); rec.Code != 404 {
		t.Fatalf("forged draft cookie: %d", rec.Code)
	}
	other := preview.SignDraft(key, testsite.Beta, draft, preview.PurposeDraftCookie, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+other); rec.Code != 404 {
		t.Fatalf("draft under another site: %d", rec.Code)
	}
	if _, _, ok := preview.Verify(key, cookie, preview.PurposeCookie, time.Now()); ok {
		t.Fatal("draft cookie verifies as a site cookie")
	}
	missing := preview.SignDraft(key, testsite.Alpha, "d_ffffffffffffffffffff", preview.PurposeDraftCookie, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+missing); rec.Code != 404 {
		t.Fatalf("missing draft: %d", rec.Code)
	}
}
