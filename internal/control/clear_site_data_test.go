package control

import (
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
)

// Clearing site data belongs to the preview host only. The panel's own answers never carry it:
// it would sign the administrator out or wipe the panel's settings in the browser.
func previewEnv(t *testing.T) *env {
	return newEnvWith(t, func(c *config.Config) {
		c.PreviewHost = "p.example.com"
		c.PreviewURL = "https://p.example.com"
	})
}

func TestPanelNeverSendsClearSiteData(t *testing.T) {
	t.Parallel()
	e := previewEnv(t)
	c, csrf := e.login()
	id := e.createSite(c, csrf, "Cedar", "cedar.example.com")
	for _, rec := range []struct {
		name string
		r    req
	}{
		{"page", req{method: "GET", path: "/"}},
		{"session", req{method: "GET", path: "/api/session", cookie: c}},
		{"preview link", req{method: "POST", path: "/api/sites/" + id + "/preview", origin: origin, cookie: c, csrf: csrf}},
		{"thumbnail", req{method: "GET", path: "/api/sites/" + id + "/thumbnail", cookie: c}},
		{"sign out", req{method: "DELETE", path: "/api/session", origin: origin, cookie: c, csrf: csrf}},
	} {
		if got := e.do(rec.r).Header().Get("Clear-Site-Data"); got != "" {
			t.Errorf("%s: Clear-Site-Data %q", rec.name, got)
		}
	}
}

// A preview link is short-lived (it opens once on the preview host); the thumbnail lives longer.
func TestPreviewLinkIsShortLived(t *testing.T) {
	t.Parallel()
	e := previewEnv(t)
	c, csrf := e.login()
	id := e.createSite(c, csrf, "Cedar", "cedar.example.com")
	for path, want := range map[string]time.Duration{"/preview": preview.LinkTTL, "/thumbnail": preview.TTL} {
		method := "POST"
		if path == "/thumbnail" {
			method = "GET"
		}
		rec := e.do(req{method: method, path: "/api/sites/" + id + path, origin: origin, cookie: c, csrf: csrf})
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		exp, err := time.Parse(time.RFC3339, decodeBody(t, rec)["expires_at"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if left := time.Until(exp); left > want || left < want-time.Minute {
			t.Fatalf("%s lives %v, want about %v", path, left, want)
		}
	}
}
