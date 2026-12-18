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
	expired := preview.Sign(key, testsite.Off, time.Now().Add(-time.Minute))
	if rec := f.do("GET", "p.panel.example.com", preview.OpenPath+expired); rec.Code != 404 {
		t.Fatalf("expired token: %d", rec.Code)
	}

	// The suspended site can be previewed: link → cookie → site, private and not indexed.
	token := preview.Sign(key, testsite.Off, time.Now().Add(preview.TTL))
	open := f.do("GET", "p.panel.example.com", preview.OpenPath+token)
	if open.Code != http.StatusFound || open.Header().Get("Location") != "/" {
		t.Fatalf("open: %d %v", open.Code, open.Header())
	}
	cookie := open.Header().Get("Set-Cookie")
	for _, attr := range []string{preview.CookieName + "=" + token, "HttpOnly", "Secure", "SameSite=Lax", "Path=/"} {
		if !strings.Contains(cookie, attr) {
			t.Fatalf("cookie lacks %q: %s", attr, cookie)
		}
	}
	rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+token)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "suspended site") {
		t.Fatalf("preview: %d %q", rec.Code, rec.Body.String())
	}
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
	// A cookie signed with another key is useless.
	other := preview.Sign([]byte("another key 0123456789abcdef0123"), testsite.Alpha, time.Now().Add(time.Hour))
	if rec := f.do("GET", "p.panel.example.com", "/", "Cookie", preview.CookieName+"="+other); rec.Code != 404 {
		t.Fatalf("foreign cookie: %d", rec.Code)
	}
}
