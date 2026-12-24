package control

import "testing"

func TestWhatsNewBase(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"v0.2.0": "0.2.0", "0.2.0": "0.2.0", "v0.2.0-rc.3": "0.2.0", "v1.10.12": "1.10.12",
		"dev": "", "": "", "v0.2.0-3-gabc1234": "", "v0.2.0-dirty": "", "v0.2": "",
	} {
		if got := whatsNewBase(in); got != want {
			t.Errorf("whatsNewBase(%q) = %q, want %q", in, got, want)
		}
	}
}

// The administrator's last seen release is kept on the server and comes with the session.
func TestWhatsNewSeen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.s.updateVersion = "v0.2.0-rc.1"
	cookie, csrf := e.login()
	m := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: cookie}))
	if m["version"] != "v0.2.0-rc.1" || m["whats_new_seen"] != nil {
		t.Fatalf("session before: %v", m)
	}
	if rec := e.do(req{method: "POST", path: "/api/whats-new/seen", cookie: cookie, origin: origin}); rec.Code != 403 {
		t.Fatalf("without the CSRF token: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: "/api/whats-new/seen", origin: origin}); rec.Code != 401 {
		t.Fatalf("signed out: %d", rec.Code)
	}
	rec := e.do(req{method: "POST", path: "/api/whats-new/seen", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 || decodeBody(t, rec)["whats_new_seen"] != "0.2.0" {
		t.Fatalf("seen: %d %s", rec.Code, rec.Body.String())
	}
	if m := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: cookie})); m["whats_new_seen"] != "0.2.0" {
		t.Fatalf("session after: %v", m)
	}
	// A development build stores nothing and leaves the last release as it was.
	e.s.updateVersion = "v0.2.0-4-gabc1234"
	rec = e.do(req{method: "POST", path: "/api/whats-new/seen", cookie: cookie, csrf: csrf, origin: origin})
	if rec.Code != 200 || decodeBody(t, rec)["whats_new_seen"] != "0.2.0" {
		t.Fatalf("dev build: %d %s", rec.Code, rec.Body.String())
	}
}

// A new installation has nothing new to show: the setup marks the running release as seen.
func TestWhatsNewSeenAfterSetup(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.s.updateVersion = "v0.3.1"
	body := `{"token":"` + e.s.setup.Value() + `","username":"admin","password":"` + password + `"}`
	rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body})
	if m := decodeBody(t, rec); rec.Code != 200 || m["whats_new_seen"] != "0.3.1" || m["version"] != "v0.3.1" {
		t.Fatalf("setup: %d %v", rec.Code, m)
	}
}
