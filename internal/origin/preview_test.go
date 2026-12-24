package origin

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func TestPreviewHost(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	key := []byte("0123456789abcdef0123456789abcdef")
	m := f.store.Manifest()
	m.PreviewHost, m.PreviewKey = "p.panel.example.com", hex.EncodeToString(key)
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)

	// Without a cookie the preview host serves nothing.
	if rec := f.do("GET", "p.panel.example.com", "/"); rec.Code != 404 {
		t.Fatalf("no cookie: %d", rec.Code)
	}
	// A bad or expired link is refused.
	if rec := f.do("GET", "p.panel.example.com", preview.OpenPath+"s_off.1.x"); rec.Code != 404 || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("bad token: %d", rec.Code)
	}
	expired := preview.Sign(key, testsite.Off, preview.PurposePreview, time.Now().Add(-time.Minute))
	if rec := f.do("GET", "p.panel.example.com", preview.OpenPath+expired); rec.Code != 404 {
		t.Fatalf("expired token: %d", rec.Code)
	}

	// The suspended site can be previewed: link → cookie → site, private and not indexed.
	token := preview.Sign(key, testsite.Off, preview.PurposePreview, time.Now().Add(preview.TTL))
	open := f.do("GET", "p.panel.example.com", preview.OpenPath+token)
	if open.Code != http.StatusFound || open.Header().Get("Location") != "/" {
		t.Fatalf("open: %d %v", open.Code, open.Header())
	}
	// Opening a preview clears what the previously previewed site left on this origin.
	if got := open.Header().Get("Clear-Site-Data"); got != `"storage", "executionContexts"` {
		t.Fatalf("Clear-Site-Data on open: %q", got)
	}
	cookie := open.Header().Get("Set-Cookie")
	for _, attr := range []string{preview.CookieName + "=cookie.", "Max-Age=3600", "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, attr) {
			t.Fatalf("cookie lacks %q: %s", attr, cookie)
		}
	}
	session := strings.TrimPrefix(strings.Split(cookie, ";")[0], preview.CookieName+"=")
	// The link works once, and the link itself is no cookie.
	if rec := f.do("GET", "p.panel.example.com", preview.OpenPath+token); rec.Code != 404 || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("link opened twice: %d", rec.Code)
	}
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+token); rec.Code != 404 {
		t.Fatalf("link used as a cookie: %d", rec.Code)
	}
	token = session
	rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+token)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "suspended site") {
		t.Fatalf("preview: %d %q", rec.Code, rec.Body.String())
	}
	// Never in the HTTP cache: that is why opening a preview does not clear the cache.
	if rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("X-Robots-Tag") == "" {
		t.Fatalf("preview headers: %v", rec.Header())
	}
	// Absolute links of the site work (no path prefix).
	if rec := f.do("GET", "p.panel.example.com", "/index.html", "Cookie", preview.CookieName+"="+token); rec.Code != 200 {
		t.Fatalf("absolute path: %d", rec.Code)
	}
	// The public domain of the suspended site still answers 503.
	if rec := f.do("GET", testsite.OffHost, "/"); rec.Code != 503 {
		t.Fatalf("public domain: %d", rec.Code)
	}
	// Only opening a link clears; the pages of the preview and of public sites never do.
	for _, rec := range []*httptest.ResponseRecorder{
		f.do("GET", "p.panel.example.com", "/index.html", "Cookie", preview.CookieName+"="+token),
		f.do("GET", testsite.OffHost, "/"),
	} {
		if got := rec.Header().Get("Clear-Site-Data"); got != "" {
			t.Fatalf("Clear-Site-Data outside the opening link: %q", got)
		}
	}
	// A cookie signed with another key is useless.
	other := preview.Sign([]byte("another key 0123456789abcdef0123"), testsite.Alpha, preview.PurposePreview, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+other); rec.Code != 404 {
		t.Fatalf("foreign cookie: %d", rec.Code)
	}
	// No file of a site, not even one that exists, is served as a service worker script on the
	// shared preview origin, even with a valid preview cookie.
	sw := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+token, "Service-Worker", "script")
	if sw.Code == http.StatusOK {
		t.Fatalf("service worker script served on preview host: %d", sw.Code)
	}
	// A thumbnail token and a preview token are not interchangeable.
	thumb := preview.Sign(key, testsite.Off, preview.PurposeThumb, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", preview.OpenPath+thumb); rec.Code != 404 {
		t.Fatalf("thumbnail token opened preview: %d", rec.Code)
	}
	if rec := f.do("GET", "p.panel.example.com", preview.ThumbPath+token+"/"); rec.Code != 404 {
		t.Fatalf("preview token served thumbnail: %d", rec.Code)
	}
}
