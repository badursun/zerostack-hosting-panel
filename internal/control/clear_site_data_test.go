package control

import "testing"

// Clearing site data belongs to the preview host only. The panel's own answers never carry it:
// it would sign the administrator out or wipe the panel's settings in the browser.
func TestPanelNeverSendsClearSiteData(t *testing.T) {
	e := newEnv(t)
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
