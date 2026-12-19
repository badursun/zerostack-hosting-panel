package origin

import (
	"bytes"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func holdManifest(t *testing.T, f *fixture, change func(m *manifest.Manifest)) {
	t.Helper()
	change(f.store.Manifest())
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)
}

func TestHoldingPagesUseDefaultsSettingsAndLanguage(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	rec := f.do("GET", testsite.OffHost, "/anything")
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Retry-After") != "3600" {
		t.Fatalf("suspended headers: %d %v", rec.Code, rec.Header())
	}
	head := f.do("HEAD", testsite.OffHost, "/")
	if head.Code != 503 || head.Body.Len() != 0 || head.Header().Get("Content-Length") == "" {
		t.Fatalf("HEAD: %d len=%d", head.Code, head.Body.Len())
	}

	holdManifest(t, f, func(m *manifest.Manifest) {
		m.PublicLang = "auto"
		m.Holding = &manifest.Holding{
			Page: holding.Page{Template: holding.TemplateContact, Title: `<script>alert("t")</script>`, Text: "A & B <b>x</b>"},
			Contact: holding.Contact{
				Name: "Gallery", Phone: "+1 555 0100", Email: "hello@example.com", Website: "https://example.com/?a=1&b=2",
			},
		}
	})
	rec = f.do("GET", testsite.OffHost, "/", "Accept-Language", "tr-TR,tr;q=0.9")
	if rec.Code != 503 || rec.Header().Get("Content-Language") != "tr" || !strings.Contains(rec.Header().Get("Vary"), "Accept-Language") {
		t.Fatalf("language: %d %v", rec.Code, rec.Header())
	}
	body := rec.Body.String()
	for _, bad := range []string{"<script", "<b>x</b>"} {
		if strings.Contains(body, bad) {
			t.Fatalf("unescaped %q in %s", bad, body)
		}
	}
	for _, want := range []string{"&lt;script&gt;", "A &amp; B &lt;b&gt;x&lt;/b&gt;", "Gallery", "İletişim", "hello@example.com", `href="https://example.com/?a=1&amp;b=2"`} {
		if !strings.Contains(body, want) {
			t.Errorf("holding page lacks %q", want)
		}
	}
	en := f.do("GET", testsite.OffHost, "/", "Accept-Language", "en-US").Body.String()
	if !strings.Contains(en, "Contact") || strings.Contains(en, "İletişim") {
		t.Fatalf("english language choice: %s", en)
	}
	// A fixed language ignores Accept-Language.
	holdManifest(t, f, func(m *manifest.Manifest) { m.PublicLang = "tr" })
	if got := f.do("GET", testsite.OffHost, "/", "Accept-Language", "en").Header().Get("Content-Language"); got != "tr" {
		t.Fatalf("fixed language: %q", got)
	}
	if rec := f.do("POST", testsite.OffHost, "/"); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("form post not refused: %d", rec.Code)
	}
}

func TestMaintenancePageRetryAfterAndAutomaticReturn(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	until := time.Now().UTC().Add(30 * time.Minute).Truncate(time.Second)
	holdManifest(t, f, func(m *manifest.Manifest) {
		s := m.Sites[testsite.Alpha]
		s.State = manifest.StateSuspended
		s.Maintenance = &manifest.Maintenance{Until: &until}
		m.Sites[testsite.Alpha] = s
	})
	rec := f.do("GET", testsite.AlphaHost, "/")
	if rec.Code != 503 || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("maintenance: %d %v", rec.Code, rec.Header())
	}
	retry, err := strconv.Atoi(rec.Header().Get("Retry-After"))
	if err != nil || retry <= 0 || retry > 1800 {
		t.Fatalf("Retry-After %q: %v", rec.Header().Get("Retry-After"), err)
	}
	if !strings.Contains(rec.Body.String(), "This website is under maintenance") || !strings.Contains(rec.Body.String(), "color-scheme") {
		t.Fatalf("maintenance page: %s", rec.Body.String())
	}
	// Once the stored end time has passed origin serves the site again, without control
	// writing a new manifest.
	past := time.Now().UTC().Add(-time.Second)
	holdManifest(t, f, func(m *manifest.Manifest) {
		s := m.Sites[testsite.Alpha]
		s.Maintenance = &manifest.Maintenance{Until: &past}
		m.Sites[testsite.Alpha] = s
	})
	if rec := f.do("GET", testsite.AlphaHost, "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "<h1>Alpha</h1>") {
		t.Fatalf("site did not return after maintenance: %d %s", rec.Code, rec.Body.String())
	}

	// No end time: maintenance stays until control changes the manifest.
	holdManifest(t, f, func(m *manifest.Manifest) {
		s := m.Sites[testsite.Alpha]
		s.Maintenance = &manifest.Maintenance{}
		m.Sites[testsite.Alpha] = s
	})
	rec = f.do("GET", testsite.AlphaHost, "/")
	if rec.Code != 503 || rec.Header().Get("Retry-After") != "3600" {
		t.Fatalf("maintenance without end: %d %v", rec.Code, rec.Header())
	}
}

func TestHoldingLogoAndSiteOverride(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	logoBytes := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{7}, 40)...)
	store := content.Store{Root: f.store.Dir}
	hash, size, err := store.PutObject(holding.StoreSite, bytes.NewReader(logoBytes))
	if err != nil {
		t.Fatal(err)
	}
	logo := holding.Logo{SHA256: hash, Size: size, Type: "image/png"}
	holdManifest(t, f, func(m *manifest.Manifest) {
		m.Holding = &manifest.Holding{Page: holding.Page{Template: holding.TemplatePlain, Title: "Default"}}
		s := m.Sites[testsite.Alpha]
		s.State = manifest.StateSuspended
		s.Holding = &holding.Page{Template: holding.TemplateLogo, Title: "Alpha holds", Logo: &logo}
		m.Sites[testsite.Alpha] = s
	})
	rec := f.do("GET", testsite.AlphaHost, "/")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "Alpha holds") {
		t.Fatalf("site override: %d %s", rec.Code, rec.Body.String())
	}
	wantSrc := "data:image/png;base64," + base64.StdEncoding.EncodeToString(logoBytes)
	if !strings.Contains(rec.Body.String(), `<img class="logo" src="`+wantSrc+`"`) {
		t.Fatalf("logo not served from the content store: %s", rec.Body.String())
	}
	// The other site still uses the installation default.
	if other := f.do("GET", testsite.OffHost, "/").Body.String(); !strings.Contains(other, "Default") || strings.Contains(other, "Alpha holds") {
		t.Fatalf("default not used by other site: %s", other)
	}
	// A missing logo object leaves the page readable without the image.
	holdManifest(t, f, func(m *manifest.Manifest) {
		s := m.Sites[testsite.Alpha]
		bad := *s.Holding
		bad.Title = "Alpha holds 2"
		s.Holding = &bad
		m.Sites[testsite.Alpha] = s
	})
	// The snapshot was built while the object existed; write a manifest with another hash.
	holdManifest(t, f, func(m *manifest.Manifest) {
		s := m.Sites[testsite.Alpha]
		missing := holding.Logo{SHA256: strings.Repeat("a", 64), Size: 48, Type: "image/png"}
		page := *s.Holding
		page.Logo = &missing
		s.Holding = &page
		m.Sites[testsite.Alpha] = s
	})
	rec = f.do("GET", testsite.AlphaHost, "/")
	if rec.Code != 503 || !strings.Contains(rec.Body.String(), "Alpha holds 2") || strings.Contains(rec.Body.String(), "<img") {
		t.Fatalf("missing logo fallback: %d %s", rec.Code, rec.Body.String())
	}
}
