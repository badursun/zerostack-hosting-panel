package control

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

func pngHoldingLogo(n int) []byte {
	b := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{3}, n)...)
	return b
}

func TestHoldingSettingsLogoAndPreview(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()

	// Logo upload validates by content, not by filename.
	rec := e.multipart("POST", "/api/holding/logo", cookie, csrf, nil, pngHoldingLogo(40))
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
	}
	var up struct {
		Logo holding.Logo `json:"logo"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil || up.Logo.Type != "image/png" || up.Logo.Size != 48 || len(up.Logo.SHA256) != 64 {
		t.Fatalf("logo response: %s %v", rec.Body.String(), err)
	}
	if rec := e.multipart("POST", "/api/holding/logo", cookie, csrf, nil, []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`)); rec.Code != 422 || errCode(t, rec) != "holding.logo_type" {
		t.Fatalf("svg upload: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.multipart("POST", "/api/holding/logo", cookie, csrf, nil, pngHoldingLogo(holding.MaxLogoBytes)); rec.Code != 413 || errCode(t, rec) != "holding.logo_too_large" {
		t.Fatalf("large upload: %d %s", rec.Code, rec.Body.String())
	}

	page := map[string]any{"template": "logo", "title": "  Soon <b>  ", "text": " Updates ", "logo": up.Logo}
	body, _ := json.Marshal(map[string]any{
		"holding_page":    page,
		"contact_details": map[string]string{"name": "Gallery", "phone": "+1 555", "email": "hello@example.com", "website": "example.com"},
	})
	body = []byte(withVersion(string(body), "version", e.settingsVersion(t, cookie)))
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin, body: string(body)}); rec.Code != 200 {
		t.Fatalf("settings: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/settings", cookie: cookie})
	var view struct {
		PublicPagesLanguage string          `json:"public_pages_language"`
		HoldingPage         holding.Page    `json:"holding_page"`
		ContactDetails      holding.Contact `json:"contact_details"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.PublicPagesLanguage != "en" || view.HoldingPage.Template != "logo" || view.HoldingPage.Title != "Soon <b>" || view.ContactDetails.Website != "https://example.com" {
		t.Fatalf("settings view: %s", rec.Body.String())
	}
	// A page that names a logo that was never uploaded is refused.
	bad, _ := json.Marshal(map[string]any{"holding_page": map[string]any{"template": "logo", "logo": holding.Logo{SHA256: strings.Repeat("a", 64), Size: 10, Type: "image/png"}}})
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(string(bad), "version", e.settingsVersion(t, cookie))}); rec.Code != 422 || errCode(t, rec) != "holding.logo_missing" {
		t.Fatalf("missing logo save: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"contact_details":{"email":"nope"}}`, "version", e.settingsVersion(t, cookie))}); rec.Code != 422 || errCode(t, rec) != "holding.invalid_contact_email" {
		t.Fatalf("bad contact: %d %s", rec.Code, rec.Body.String())
	}

	// Preview renders the unsaved description as an escaped same-origin HTML document.
	preview := map[string]any{
		"state":           "maintenance",
		"page":            map[string]any{"template": "contact", "title": `<script>alert(1)</script>`, "text": "A & B"},
		"contact_details": map[string]string{"name": "Gallery", "phone": "+1 555", "email": "hello@example.com", "website": "https://example.com"},
	}
	raw, _ := json.Marshal(preview)
	rec = e.do(req{method: "GET", path: "/api/holding/preview?d=" + base64.RawURLEncoding.EncodeToString(raw), cookie: cookie})
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("preview: %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'") || rec.Header().Get("X-Frame-Options") != "SAMEORIGIN" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("preview headers: %v", rec.Header())
	}
	html := rec.Body.String()
	if strings.Contains(html, "<script>alert") || !strings.Contains(html, "&lt;script&gt;") || !strings.Contains(html, "Gallery") || !strings.Contains(html, "hello@example.com") {
		t.Fatalf("preview body: %s", html)
	}
	// The preview needs a signed-in panel session.
	if rec := e.do(req{method: "GET", path: "/api/holding/preview?d=" + base64.RawURLEncoding.EncodeToString(raw)}); rec.Code != 401 {
		t.Fatalf("anonymous preview: %d", rec.Code)
	}
}

func TestSiteHoldingAndMaintenanceAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "Alpha", "alpha.example.com", map[string]string{"index.html": "<h1>a</h1>"})
	up := e.multipart("POST", "/api/holding/logo", cookie, csrf, nil, pngHoldingLogo(20))
	var logo struct {
		Logo holding.Logo `json:"logo"`
	}
	json.Unmarshal(up.Body.Bytes(), &logo)

	rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/holding", cookie: cookie})
	var gh struct {
		Holding struct {
			UseDefault  bool            `json:"use_default"`
			Page        holding.Page    `json:"page"`
			DefaultPage holding.Page    `json:"default_page"`
			Contact     holding.Contact `json:"contact_details"`
		} `json:"holding"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gh); err != nil || rec.Code != 200 || !gh.Holding.UseDefault || gh.Holding.Page.Template != "plain" || gh.Holding.DefaultPage.Template != "plain" {
		t.Fatalf("default site holding: %d %s %v", rec.Code, rec.Body.String(), err)
	}
	own := map[string]any{"use_default": false, "page": map[string]any{"template": "contact", "title": "Own title", "text": "Own text"}}
	body, _ := json.Marshal(own)
	body = []byte(withVersion(string(body), "version", e.holdingVersion(t, cookie, id)))
	rec = e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin, body: string(body)})
	if rec.Code != 200 {
		t.Fatalf("put site holding: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &gh); err != nil || gh.Holding.UseDefault || gh.Holding.Page.Title != "Own title" {
		t.Fatalf("site holding after put: %s", rec.Body.String())
	}
	// A logo can be used by the site override too.
	withLogo, _ := json.Marshal(map[string]any{"use_default": false, "page": map[string]any{"template": "logo", "logo": logo.Logo}})
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(string(withLogo), "version", e.holdingVersion(t, cookie, id))}); rec.Code != 200 {
		t.Fatalf("logo site holding: %d %s", rec.Code, rec.Body.String())
	}
	reset, _ := json.Marshal(map[string]any{"use_default": true})
	reset = []byte(withVersion(string(reset), "version", e.holdingVersion(t, cookie, id)))
	rec = e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin, body: string(reset)})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"use_default":true`) {
		t.Fatalf("reset site holding: %d %s", rec.Code, rec.Body.String())
	}

	// Maintenance end must be a valid future time.
	past := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"maintenance","maintenance_until":"not-a-time"}`}); rec.Code != 422 || errCode(t, rec) != "site.invalid_maintenance_until" {
		t.Fatalf("bad maintenance end: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"maintenance","maintenance_until":"` + past + `"}`}); rec.Code != 422 || errCode(t, rec) != "site.invalid_maintenance_until" {
		t.Fatalf("past maintenance end: %d %s", rec.Code, rec.Body.String())
	}
	until := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	rec = e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"maintenance","maintenance_until":"` + until.Format(time.RFC3339) + `"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"maintenance"`) || !strings.Contains(rec.Body.String(), until.Format(time.RFC3339)) {
		t.Fatalf("maintenance: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/sites/" + id, cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"maintenance"`) || !strings.Contains(rec.Body.String(), `"maintenance_until":"`+until.Format(time.RFC3339)+`"`) {
		t.Fatalf("site after maintenance: %d %s", rec.Code, rec.Body.String())
	}
	// Deleting is refused while in maintenance.
	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Alpha"}`}); rec.Code != 422 || errCode(t, rec) != "site.delete_active" {
		t.Fatalf("delete maintenance: %d %s", rec.Code, rec.Body.String())
	}
	// Ending maintenance brings the site back; it can then be suspended and deleted as before.
	rec = e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"active"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"active"`) {
		t.Fatalf("end maintenance: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/sites/" + id, cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"state":"active"`) || strings.Contains(rec.Body.String(), `"maintenance_until"`) {
		t.Fatalf("site after end: %d %s", rec.Code, rec.Body.String())
	}
	// Suspended sites cannot enter maintenance directly.
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`}); rec.Code != 200 {
		t.Fatalf("suspend: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"maintenance"}`}); rec.Code != 422 || errCode(t, rec) != "site.invalid_state" {
		t.Fatalf("maintenance while suspended: %d %s", rec.Code, rec.Body.String())
	}
	// Every mutation was audited.
	rec = e.do(req{method: "GET", path: "/api/audit?limit=100", cookie: cookie})
	for _, action := range []string{"settings.update", "site.update", "site.state"} {
		if !strings.Contains(rec.Body.String(), `"action":"`+action+`"`) {
			t.Errorf("audit lacks %s", action)
		}
	}
}
