package control

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

// New mutating routes (updates, onboarding, images, Cloudflare protection) must go through
// the same session, Origin and CSRF checks as every other route. The concrete paths also prove
// that the routes are registered: an unknown /api/ path would answer 404 before the guard.
func TestNewMutatingEndpointsRequireOriginAndCSRF(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	otherCookie, otherCSRF := e.login()
	_ = otherCookie
	paths := []struct{ method, path string }{
		{http.MethodPost, "/api/update/check"},
		{http.MethodPost, "/api/update/apply"},
		{http.MethodPut, "/api/update/settings"},
		{http.MethodPut, "/api/onboarding"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/images"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/images/stop"},
		{http.MethodPut, "/api/sites/s_0123456789abcdef0123/cloudflare/attack"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/cloudflare/bot/preview"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/cloudflare/bot/apply"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/cloudflare/dns/apply"},
		{http.MethodPost, "/api/sites/s_0123456789abcdef0123/cloudflare/certificate"},
		{http.MethodDelete, "/api/sites/s_0123456789abcdef0123/cloudflare/certificate"},
	}
	for _, rt := range paths {
		name := rt.method + " " + rt.path
		// Without a session, with a valid Origin: authentication is required.
		if rec := e.do(req{method: rt.method, path: rt.path, origin: origin, body: "{}"}); rec.Code != http.StatusUnauthorized || errCode(t, rec) != "auth.required" {
			t.Errorf("%s without session: %d %s", name, rec.Code, rec.Body.String())
		}
		// A session alone is not enough: the Origin must be this panel.
		for _, o := range []string{"", "https://evil.example", "http://panel.example.com", "null"} {
			if rec := e.do(req{method: rt.method, path: rt.path, origin: o, cookie: cookie, csrf: csrf, body: "{}"}); rec.Code != http.StatusForbidden || errCode(t, rec) != "request.origin" {
				t.Errorf("%s origin=%q: %d %s", name, o, rec.Code, rec.Body.String())
			}
		}
		if rec := e.do(req{method: rt.method, path: rt.path, origin: origin, cookie: cookie, csrf: csrf, body: "{}",
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"}}); rec.Code != http.StatusForbidden {
			t.Errorf("%s cross-site fetch: %d", name, rec.Code)
		}
		for _, token := range []string{"", "forged", otherCSRF} {
			if rec := e.do(req{method: rt.method, path: rt.path, origin: origin, cookie: cookie, csrf: token, body: "{}"}); rec.Code != http.StatusForbidden || errCode(t, rec) != "request.csrf" {
				t.Errorf("%s csrf=%q: %d %s", name, token, rec.Code, rec.Body.String())
			}
		}
	}
}

// A spoofed proxy header must not change any decision: host lock, client address, origin
// check or the scheme. Trusted peers may only refine the client address through the right-most
// untrusted X-Forwarded-For hop.
func TestForwardedHeaderSpoofingTrustedAndUntrusted(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	const trusted = "10.0.0.5:443"
	const untrusted = "198.51.100.7:9999"
	e.s.auth.CreateAdmin(context.Background(), "admin", password)

	// Host and origin decisions with spoofed headers from both kinds of peer.
	cases := []struct {
		name, method, path, host, remote, wantOrigin string
		headers                                      map[string]string
		want                                         int
		wantCode                                     string
	}{
		// Site host stays locked even with every forwarding header pointing at the panel.
		{name: "untrusted XFH on site host", method: "GET", path: "/api/health", host: "site.example.com", remote: untrusted,
			headers: map[string]string{"X-Forwarded-Host": panelHost, "X-Forwarded-Proto": "https", "Forwarded": "host=" + panelHost + ";proto=https"}, want: 404},
		{name: "trusted XFH on site host", method: "GET", path: "/api/health", host: "site.example.com", remote: trusted,
			headers: map[string]string{"X-Forwarded-Host": panelHost, "X-Forwarded-Proto": "https", "Forwarded": "host=" + panelHost + ";proto=https"}, want: 404},
		// A panel request with an untrusted XFH or any Forwarded host is still the panel.
		{name: "untrusted XFH ignored", method: "GET", path: "/api/health", host: panelHost, remote: untrusted,
			headers: map[string]string{"X-Forwarded-Host": "evil.example"}, want: 200},
		{name: "Forwarded ignored on panel", method: "GET", path: "/api/health", host: panelHost, remote: trusted,
			headers: map[string]string{"Forwarded": "host=evil.example;proto=https"}, want: 200},
		// X-Forwarded-Proto cannot make a plaintext Origin acceptable, trusted or not.
		{name: "untrusted XFP does not relax origin", method: "POST", path: "/api/update/check", host: panelHost, remote: untrusted, wantOrigin: "http://panel.example.com",
			headers: map[string]string{"X-Forwarded-Proto": "https"}, want: 403, wantCode: "request.origin"},
		{name: "trusted XFP does not relax origin", method: "POST", path: "/api/update/check", host: panelHost, remote: trusted, wantOrigin: "http://panel.example.com",
			headers: map[string]string{"X-Forwarded-Proto": "https", "Forwarded": "proto=https"}, want: 403, wantCode: "request.origin"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := c.wantOrigin
			rec := e.do(req{method: c.method, path: c.path, host: c.host, remote: c.remote, headers: c.headers, origin: o, body: "{}"})
			if rec.Code != c.want {
				t.Fatalf("code %d, want %d: %s", rec.Code, c.want, rec.Body.String())
			}
			if c.wantCode != "" && errCode(t, rec) != c.wantCode {
				t.Fatalf("code %s, want %s", errCode(t, rec), c.wantCode)
			}
		})
	}

	// Rotating X-Forwarded-For from an untrusted peer does not escape the brute-force lockout.
	lock := newEnv(t)
	lock.s.auth.CreateAdmin(context.Background(), "admin", password)
	for i := range 5 {
		rec := lock.do(req{method: "POST", path: "/api/session", origin: origin, remote: untrusted,
			headers: map[string]string{"X-Forwarded-For": "192.0.2." + strconv.Itoa(i+1), "Forwarded": "for=198.51.100.1"},
			body:    `{"username":"admin","password":"wrong password 123"}`})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i+1, rec.Code)
		}
	}
	if rec := lock.do(req{method: "POST", path: "/api/session", origin: origin, remote: untrusted,
		headers: map[string]string{"X-Forwarded-For": "192.0.2.99"},
		body:    `{"username":"admin","password":"` + password + `"}`}); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("spoofed XFF bypassed the lockout: %d", rec.Code)
	}

	// A trusted proxy's left-most (client-supplied) hop is ignored; the right-most untrusted
	// hop is the client address recorded in the audit log. Forwarded is not consulted.
	audit := newEnv(t)
	audit.s.auth.CreateAdmin(context.Background(), "admin", password)
	rec := audit.do(req{method: "POST", path: "/api/session", origin: origin, remote: trusted,
		headers: map[string]string{"X-Forwarded-For": "192.0.2.77, 203.0.113.50, 10.9.9.9", "Forwarded": "for=198.51.100.9"},
		body:    `{"username":"admin","password":"wrong password 123"}`})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	var ip string
	if err := audit.s.db.R.QueryRow(`SELECT ip FROM audit_log WHERE action = 'auth.login' ORDER BY id DESC LIMIT 1`).Scan(&ip); err != nil {
		t.Fatal(err)
	}
	if ip != "203.0.113.0/24" {
		t.Fatalf("audit ip %q, want the right-most untrusted hop 203.0.113.0/24", ip)
	}
	// From an untrusted peer the same headers are ignored and the peer is recorded.
	rec = audit.do(req{method: "POST", path: "/api/session", origin: origin, remote: untrusted,
		headers: map[string]string{"X-Forwarded-For": "203.0.113.50", "Forwarded": "for=198.51.100.9"},
		body:    `{"username":"admin","password":"wrong password 123"}`})
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("untrusted login: %d", rec.Code)
	}
	if err := audit.s.db.R.QueryRow(`SELECT ip FROM audit_log WHERE action = 'auth.login' ORDER BY id DESC LIMIT 1`).Scan(&ip); err != nil {
		t.Fatal(err)
	}
	if ip != "198.51.100.0/24" {
		t.Fatalf("audit ip %q, want the peer 198.51.100.0/24", ip)
	}
}

// A canary stored as a secret must never appear in logs, audit rows, API responses or the
// panel page. Every GET route (including update, onboarding, images and Cloudflare protection)
// is requested so a new endpoint that echoes a secret is caught at once.
func TestCanarySecretsNeverInLogsOrResponses(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	const canary = "canary-secret-7f3a9c"
	e := newEnvWith(t, func(c *config.Config) {
		c.S3SecretKey = config.NewSecret(canary)
	})
	ctx := context.Background()
	for _, name := range []string{"mail.smtp.password", "mail.resend.api_key", "cloudflare.token", "git.token"} {
		if err := e.s.secrets.Set(ctx, name, canary); err != nil {
			t.Fatal(err)
		}
	}
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Canary", "canary.example.com")

	// A canary in a request body (wrong password) and in a stored setting must not come back.
	_ = e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"` + canary + `"}`})

	var bodies strings.Builder
	// Request every GET route with a concrete path so route guards and handlers run.
	seen := 0
	for _, rt := range e.s.routes {
		if rt.method != http.MethodGet {
			continue
		}
		p := strings.NewReplacer(
			"{id}", siteID,
			"{snapshot}", "20200101T000000Z",
			"{account}", "c_0123456789abcdef0123",
			"{name}", "archive-2026-01.jsonl",
		).Replace(rt.path)
		if p == "/api/audit/archives/{name}" {
			continue
		}
		rec := e.do(req{method: http.MethodGet, path: p, cookie: cookie})
		bodies.Write(rec.Body.Bytes())
		seen++
	}
	if seen < 20 {
		t.Fatalf("only %d GET routes checked", seen)
	}
	if rec := e.do(req{method: http.MethodGet, path: "/", host: panelHost}); rec.Code != 200 {
		t.Fatalf("panel page: %d", rec.Code)
	}

	var auditDump strings.Builder
	rows, err := e.s.db.R.Query(`SELECT actor || ip || action || target || result || details FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		auditDump.WriteString(s)
	}
	rows.Close()

	var secretRows strings.Builder
	srows, err := e.s.db.R.Query(`SELECT name || key_id || hex(ciphertext) FROM secrets`)
	if err != nil {
		t.Fatal(err)
	}
	for srows.Next() {
		var s string
		srows.Scan(&s)
		secretRows.WriteString(s)
	}
	srows.Close()

	for name, data := range map[string]string{
		"responses": bodies.String(),
		"logs":      e.logs.String(),
		"audit":     auditDump.String(),
		"secrets":   secretRows.String(),
	} {
		if strings.Contains(data, canary) {
			t.Errorf("%s contain the canary secret", name)
		}
	}
}

func TestWideTrustedProxySettingWarns(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, func(c *config.Config) { c.TrustedProxies = "10.0.0.0/8" })
	if !strings.Contains(e.logs.String(), "trusts a whole network") {
		t.Fatalf("a whole-network trusted proxy setting did not warn: %s", e.logs.String())
	}
}
