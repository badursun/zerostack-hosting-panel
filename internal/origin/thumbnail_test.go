package origin

import (
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/preview"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func TestRewriteRoot(t *testing.T) {
	in := `<base href="/"><link href='/a.css'><img src=/x.png srcset="/s.png 1x, /b.png 2x"><a href="//cdn.example/x"><a href="rel">` +
		`<img src="https://example.com/i.png"><i style="background:url('/bg.png')"></i>`
	want := `<base href="/P/"><link href='/P/a.css'><img src=/P/x.png srcset="/P/s.png 1x, /P/b.png 2x"><a href="//cdn.example/x"><a href="rel">` +
		`<img src="/P/i.png"><i style="background:url('/P/bg.png')"></i>`
	if got := string(rewriteRoot([]byte(in), "/P", []string{"example.com"})); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestThumbnail(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	key := []byte("0123456789abcdef0123456789abcdef")
	m := f.store.Manifest()
	m.PreviewHost, m.PreviewKey, m.PanelOrigin = "p.panel.example.com", hex.EncodeToString(key), "https://panel.example.com"
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)
	const host = "p.panel.example.com"
	base := preview.ThumbPath + preview.Sign(key, testsite.Off, preview.PurposeThumb, time.Now().Add(time.Hour))

	rec := f.do("GET", host, base+"/")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "suspended site") {
		t.Fatalf("thumbnail: %d %q", rec.Code, rec.Body.String())
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, part := range []string{"sandbox allow-scripts;", "connect-src 'none'", "frame-ancestors https://panel.example.com"} {
		if !strings.Contains(csp, part) {
			t.Errorf("CSP lacks %q: %s", part, csp)
		}
	}
	if strings.Contains(csp, "allow-same-origin") || rec.Header().Get("X-Frame-Options") != "" || rec.Header().Get("Set-Cookie") != "" {
		t.Errorf("headers: %v", rec.Header())
	}
	if rec.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Error("the token would leak in the referrer")
	}
	for _, p := range []string{
		preview.ThumbPath + "s_off.1.x/",
		preview.ThumbPath + preview.Sign(key, testsite.Off, preview.PurposeThumb, time.Now().Add(-time.Minute)) + "/",
		base + "/missing.html",
	} {
		if rec := f.do("GET", host, p); rec.Code != 404 {
			t.Errorf("%s: %d", p, rec.Code)
		}
	}
	if rec := f.do("GET", host, base+"/..%2f..%2fetc/passwd"); rec.Code != 400 {
		t.Errorf("traversal: %d", rec.Code)
	}
	// Other files keep the token out of referrers too; without a panel nothing may frame.
	m.PanelOrigin = ""
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)
	if csp := f.do("GET", host, base+"/").Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("frame-ancestors without panel: %s", csp)
	}
	// Asked for a generation this process has not read yet: the browser tries again.
	if rec := f.do("GET", host, base+"/?g=999"); rec.Code != 503 || rec.Header().Get("Refresh") != "1" {
		t.Errorf("newer generation: %d %v", rec.Code, rec.Header())
	}
	if rec := f.do("GET", host, base+"/?g=1"); rec.Code != 200 {
		t.Errorf("known generation: %d", rec.Code)
	}
	soon := preview.ThumbPath + preview.Sign(key, "s_notyetread", preview.PurposeThumb, time.Now().Add(time.Hour)) + "/"
	if rec := f.do("GET", host, soon+"?g=1"); rec.Code != 503 || rec.Header().Get("Refresh") != "1" {
		t.Errorf("new site: %d", rec.Code)
	}
	// Only the preview host serves thumbnails.
	if rec := f.do("GET", testsite.OffHost, base+"/"); rec.Code != 503 {
		t.Errorf("public domain: %d", rec.Code)
	}
}
