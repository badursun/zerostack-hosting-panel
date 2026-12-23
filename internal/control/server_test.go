package control

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/auth"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/logging"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const (
	panelHost = "panel.example.com"
	origin    = "https://panel.example.com"
	password  = "correct horse battery staple"
)

type env struct {
	t    *testing.T
	s    *Server
	h    http.Handler
	logs *bytes.Buffer
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

func newEnvWith(t *testing.T, modify func(*config.Config)) *env {
	t.Helper()
	logs := &bytes.Buffer{}
	cfg := &config.Config{
		DataDir: t.TempDir(), PanelHost: panelHost, SecretKey: config.NewSecret(secrets.GenerateKey()),
		TrustedProxies: "10.0.0.0/8", SessionIdle: 2 * time.Hour, SessionMax: 12 * time.Hour,
		HSTS: true, Location: time.UTC, ShutdownIn: time.Second, MaxUpload: 64 << 20,
	}
	if modify != nil {
		modify(cfg)
	}
	// The production logger, so redaction is exercised too.
	s, err := New(context.Background(), cfg, logging.New(logs, "json", "info"))
	if err != nil {
		t.Fatal(err)
	}
	s.auth.Params = auth.Params{Memory: 8 * 1024, Time: 1, Threads: 1}
	t.Cleanup(func() { s.Close() })
	return &env{t: t, s: s, h: s.Handler(), logs: logs}
}

type req struct {
	method, path, host, origin, csrf, body string
	cookie                                 *http.Cookie
	headers                                map[string]string
	remote                                 string
}

func (e *env) do(r req) *httptest.ResponseRecorder {
	if r.host == "" {
		r.host = panelHost
	}
	hr := httptest.NewRequest(r.method, r.path, strings.NewReader(r.body))
	hr.Host = r.host
	if r.remote != "" {
		hr.RemoteAddr = r.remote
	}
	if r.body != "" {
		hr.Header.Set("Content-Type", "application/json")
	}
	if r.origin != "" {
		hr.Header.Set("Origin", r.origin)
	}
	if r.csrf != "" {
		hr.Header.Set("X-CSRF-Token", r.csrf)
	}
	if r.cookie != nil {
		hr.AddCookie(r.cookie)
	}
	for k, v := range r.headers {
		hr.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, hr)
	return rec
}

func sessionCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatalf("no session cookie (status %d: %s)", rec.Code, rec.Body.String())
	return nil
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("invalid JSON %q", rec.Body.String())
	}
	return m
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	m := decodeBody(t, rec)
	e, _ := m["error"].(map[string]any)
	code, _ := e["code"].(string)
	return code
}

// login creates the admin (if needed) and returns a session cookie and CSRF token.
func (e *env) login() (*http.Cookie, string) {
	e.t.Helper()
	if has, _ := e.s.auth.HasAdmin(context.Background()); !has {
		if err := e.s.auth.CreateAdmin(context.Background(), "admin", password); err != nil {
			e.t.Fatal(err)
		}
	}
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"` + password + `"}`})
	if rec.Code != 200 {
		e.t.Fatalf("login: %d %s", rec.Code, rec.Body.String())
	}
	return sessionCookieOf(e.t, rec), decodeBody(e.t, rec)["csrf_token"].(string)
}

func TestHostLock(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct {
		host, remote string
		headers      map[string]string
		want         int
	}{
		{panelHost, "", nil, 200},
		{"PANEL.example.com:443", "", nil, 200},
		{"203.0.113.10", "", nil, 404},
		{"203.0.113.10:8080", "", nil, 404},
		{"customer.example.org", "", nil, 404},
		{"panel.example.com.evil.test", "", nil, 404},
		{"customer.example.org", "", map[string]string{"X-Forwarded-Host": panelHost}, 404},
		{panelHost, "10.0.0.5:1", map[string]string{"X-Forwarded-Host": "customer.example.org"}, 404},
		{panelHost, "10.0.0.5:1", map[string]string{"X-Forwarded-Host": panelHost}, 200},
		{panelHost, "198.51.100.7:1", map[string]string{"X-Forwarded-Host": "customer.example.org"}, 200}, // untrusted: ignored
		// Internal addresses, ports and container names are not the panel host either.
		{"127.0.0.1:8080", "", nil, 404},
		{"localhost:8080", "", nil, 404},
		{"control:8080", "", nil, 404},
		{"[::1]:8080", "", nil, 404},
		// A trusted proxy may only confirm the panel host, never another name in the list.
		{panelHost, "10.0.0.5:1", map[string]string{"X-Forwarded-Host": "panel.example.com, evil.example"}, 200},
		{panelHost, "10.0.0.5:1", map[string]string{"X-Forwarded-Host": "panel.example.com.evil"}, 404},
		{panelHost, "10.0.0.5:1", map[string]string{"X-Forwarded-Host": "evil.example, panel.example.com"}, 404},
		{"customer.example.org", "10.0.0.5:1", map[string]string{"X-Forwarded-Host": panelHost}, 404},
		// Forwarded is not used: it cannot open a site host or close the panel host.
		{"customer.example.org", "", map[string]string{"Forwarded": "host=" + panelHost + ";proto=https"}, 404},
		{"customer.example.org", "10.0.0.5:1", map[string]string{"Forwarded": "host=" + panelHost + ";proto=https"}, 404},
	}
	for _, c := range cases {
		for _, path := range []string{"/api/health", "/", "/api/session"} {
			rec := e.do(req{method: "GET", path: path, host: c.host, remote: c.remote, headers: c.headers})
			if rec.Code != c.want {
				t.Errorf("host=%q remote=%q %v %s: %d, want %d", c.host, c.remote, c.headers, path, rec.Code, c.want)
			}
		}
	}
}

func TestSetupFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if m := decodeBody(t, e.do(req{method: "GET", path: "/api/session"})); m["setup_required"] != true {
		t.Fatalf("fresh install must require setup: %v", m)
	}
	token := e.s.setup.Value()
	if !strings.Contains(e.logs.String(), token) {
		t.Fatal("setup token must be logged once for the operator")
	}
	if expires := e.s.setup.ExpiresAt().UTC().Format("15:04 UTC"); !strings.Contains(e.logs.String(), "valid until "+expires) ||
		!strings.Contains(e.logs.String(), `"setup_expires":"`) {
		t.Fatalf("setup token expiry not logged: %s", e.logs.String())
	}
	body := func(tok, pw string) string {
		return `{"token":"` + tok + `","username":"admin","password":"` + pw + `"}`
	}
	if rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body("wrong", password)}); rec.Code != 403 {
		t.Fatalf("wrong token: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body(token, "short")}); rec.Code != 422 {
		t.Fatalf("weak password: %d", rec.Code)
	}
	if rec := e.do(req{method: "POST", path: "/api/setup", body: body(token, password)}); rec.Code != 403 {
		t.Fatalf("setup without Origin: %d", rec.Code)
	}
	rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body(token, password)})
	if rec.Code != 200 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookie := sessionCookieOf(t, rec)
	// The first steps are open until the person ends them, and can be opened again.
	if m := decodeBody(t, rec); m["onboarding"] != true {
		t.Fatalf("first steps after the setup: %v", m)
	}
	csrf, _ := decodeBody(t, rec)["csrf_token"].(string)
	for _, open := range []string{"false", "true"} {
		if rec := e.do(req{method: "PUT", path: "/api/onboarding", cookie: cookie, csrf: csrf, origin: origin, body: `{"open":` + open + `}`}); rec.Code != 200 {
			t.Fatalf("onboarding %s: %d %s", open, rec.Code, rec.Body.String())
		}
		if m := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: cookie})); (m["onboarding"] == true) != (open == "true") {
			t.Fatalf("onboarding %s: %v", open, m)
		}
	}
	if rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body(token, password)}); rec.Code != 409 {
		t.Fatalf("second setup: %d", rec.Code)
	}
}

func TestSetupSavesPanelLanguageAsPublicLanguage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	token := e.s.setup.Value()
	body := func(lang string) string {
		return `{"token":"` + token + `","username":"admin","password":"` + password + `","language":"` + lang + `"}`
	}
	if rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body("xx")}); rec.Code != 422 {
		t.Fatalf("unsupported language: %d %s", rec.Code, rec.Body.String())
	}
	// A refused language must not use up the one-time token.
	if m := decodeBody(t, e.do(req{method: "GET", path: "/api/session"})); m["setup_required"] != true {
		t.Fatalf("token was used by a refused setup: %v", m)
	}
	rec := e.do(req{method: "POST", path: "/api/setup", origin: origin, body: body("tr")})
	if rec.Code != 200 {
		t.Fatalf("setup: %d %s", rec.Code, rec.Body.String())
	}
	cookie := sessionCookieOf(t, rec)
	settings := decodeBody(t, e.do(req{method: "GET", path: "/api/settings", cookie: cookie}))
	if settings["public_pages_language"] != "tr" {
		t.Fatalf("public pages language = %v, want tr", settings["public_pages_language"])
	}
	manifestBytes, err := os.ReadFile(filepath.Join(e.s.cfg.DataDir, "content", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest struct {
		PublicLang string `json:"public_pages_language"`
	}
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.PublicLang != "tr" {
		t.Fatalf("manifest public language = %q, want tr", manifest.PublicLang)
	}
}

func TestLoginCookieAndLogout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.s.auth.CreateAdmin(context.Background(), "admin", password)
	stale := &http.Cookie{Name: sessionCookie, Value: "attacker-chosen-id"}
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, cookie: stale, body: `{"username":"admin","password":"` + password + `"}`})
	if rec.Code != 200 {
		t.Fatalf("login: %d", rec.Code)
	}
	raw := rec.Header().Get("Set-Cookie")
	for _, attr := range []string{"__Host-zs_session=", "Path=/", "HttpOnly", "Secure", "SameSite=Strict"} {
		if !strings.Contains(raw, attr) {
			t.Errorf("cookie lacks %q: %s", attr, raw)
		}
	}
	if strings.Contains(strings.ToLower(raw), "domain=") {
		t.Error("cookie must be host-only")
	}
	c := sessionCookieOf(t, rec)
	if c.Value == stale.Value {
		t.Fatal("session fixation: login reused the presented ID")
	}
	csrf := decodeBody(t, rec)["csrf_token"].(string)

	if m := decodeBody(t, e.do(req{method: "GET", path: "/api/session", cookie: c})); m["authenticated"] != true || m["csrf_token"] != csrf {
		t.Fatalf("session info: %v", m)
	}
	if rec := e.do(req{method: "DELETE", path: "/api/session", origin: origin, cookie: c, csrf: csrf}); rec.Code != 200 {
		t.Fatalf("logout: %d", rec.Code)
	}
	if rec := e.do(req{method: "GET", path: "/api/audit", cookie: c}); rec.Code != 401 {
		t.Fatalf("session usable after logout: %d", rec.Code)
	}
}

// TestEveryRouteIsProtected enumerates the route table so new routes are covered automatically.
func TestEveryRouteIsProtected(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	otherCookie, otherCSRF := e.login()
	_ = otherCookie
	for _, rt := range e.s.routes {
		mutating := rt.method != "GET" && rt.method != "HEAD"
		name := rt.method + " " + rt.path
		body := ""
		if rt.method == "POST" {
			body = "{}"
		}
		if rt.auth {
			if rec := e.do(req{method: rt.method, path: rt.path, origin: origin, body: body}); rec.Code != 401 && rec.Code != 403 {
				t.Errorf("%s without session: %d", name, rec.Code)
			}
		}
		if !mutating {
			continue
		}
		for _, o := range []string{"", "https://evil.example", "http://panel.example.com", "null"} {
			rec := e.do(req{method: rt.method, path: rt.path, origin: o, cookie: cookie, csrf: csrf, body: body})
			if rec.Code != 403 || errCode(t, rec) != "request.origin" {
				t.Errorf("%s origin=%q: %d %s", name, o, rec.Code, rec.Body.String())
			}
		}
		rec := e.do(req{method: rt.method, path: rt.path, origin: origin, cookie: cookie, csrf: csrf, body: body,
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"}})
		if rec.Code != 403 {
			t.Errorf("%s cross-site fetch: %d", name, rec.Code)
		}
		if rt.auth {
			for _, token := range []string{"", "forged", otherCSRF} {
				rec := e.do(req{method: rt.method, path: rt.path, origin: origin, cookie: cookie, csrf: token, body: body})
				if rec.Code != 403 || errCode(t, rec) != "request.csrf" {
					t.Errorf("%s csrf=%q: %d", name, token, rec.Code)
				}
			}
		}
	}
}

func TestNoCORSAndSecurityHeaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := e.do(req{method: "GET", path: "/api/session", origin: "https://evil.example"})
	for k := range rec.Header() {
		if strings.HasPrefix(strings.ToLower(k), "access-control-") {
			t.Fatalf("CORS header %s present", k)
		}
	}
	for _, h := range []string{"Content-Security-Policy", "Strict-Transport-Security", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy"} {
		if rec.Header().Get(h) == "" {
			t.Errorf("missing %s", h)
		}
	}
	if rec := e.do(req{method: "OPTIONS", path: "/api/session", origin: "https://evil.example"}); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("preflight answered with CORS")
	}
}

func TestBruteForceLockout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.s.auth.CreateAdmin(context.Background(), "admin", password)
	var last *httptest.ResponseRecorder
	for range 6 {
		last = e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"wrong password 123"}`})
	}
	if last.Code != 429 || last.Header().Get("Retry-After") == "" {
		t.Fatalf("expected lockout, got %d", last.Code)
	}
	// Even the right password is refused while locked out.
	rec := e.do(req{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"` + password + `"}`})
	if rec.Code != 429 {
		t.Fatalf("locked out client logged in: %d", rec.Code)
	}
	// Another client is not affected.
	rec = e.do(req{method: "POST", path: "/api/session", origin: origin, remote: "198.51.100.20:1", body: `{"username":"admin","password":"` + password + `"}`})
	if rec.Code != 200 {
		t.Fatalf("other client: %d", rec.Code)
	}
}

func TestPasswordChangeEndsSessions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c1, csrf1 := e.login()
	c2, _ := e.login()
	rec := e.do(req{method: "POST", path: "/api/account/password", origin: origin, cookie: c1, csrf: csrf1,
		body: `{"current_password":"wrong password 1","new_password":"another long password"}`})
	if rec.Code != 422 || errCode(t, rec) != "auth.invalid_current_password" {
		t.Fatalf("wrong current password: %d %s", rec.Code, rec.Body.String())
	}
	// A wrong current password is a field error, not the end of the session.
	if rec := e.do(req{method: "GET", path: "/api/audit", cookie: c1}); rec.Code != 200 {
		t.Fatalf("session ended by a wrong current password: %d", rec.Code)
	}
	rec = e.do(req{method: "POST", path: "/api/account/password", origin: origin, cookie: c1, csrf: csrf1,
		body: `{"current_password":"` + password + `","new_password":"another long password"}`})
	if rec.Code != 200 {
		t.Fatalf("change: %d %s", rec.Code, rec.Body.String())
	}
	fresh := sessionCookieOf(t, rec)
	for _, c := range []*http.Cookie{c1, c2} {
		if rec := e.do(req{method: "GET", path: "/api/audit", cookie: c}); rec.Code != 401 {
			t.Fatalf("old session still valid: %d", rec.Code)
		}
	}
	if rec := e.do(req{method: "GET", path: "/api/audit", cookie: fresh}); rec.Code != 200 {
		t.Fatalf("new session: %d", rec.Code)
	}
}

func TestPasswordChangeWrongCurrentKeepsLimiterAndAudit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c, csrf := e.login()
	wrong := `{"current_password":"wrong password 1","new_password":"another long password"}`
	for i := 0; i < 5; i++ {
		rec := e.do(req{method: "POST", path: "/api/account/password", origin: origin, cookie: c, csrf: csrf, body: wrong})
		if rec.Code != 422 || errCode(t, rec) != "auth.invalid_current_password" {
			t.Fatalf("attempt %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	if rec := e.do(req{method: "POST", path: "/api/account/password", origin: origin, cookie: c, csrf: csrf, body: wrong}); rec.Code != 429 {
		t.Fatalf("sixth attempt not rate limited: %d %s", rec.Code, rec.Body.String())
	}
	var failed int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'auth.password_change' AND result = 'failed'`).Scan(&failed); err != nil {
		t.Fatal(err)
	}
	if failed != 5 {
		t.Fatalf("failed password changes in audit log = %d, want 5", failed)
	}
	// The session survives both the wrong attempts and the lockout.
	if rec := e.do(req{method: "GET", path: "/api/audit", cookie: c}); rec.Code != 200 {
		t.Fatalf("session after failed attempts: %d", rec.Code)
	}
}

func TestRequestValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct {
		body, ctype string
		want        int
	}{
		{`{"username":"a","password":"b","extra":1}`, "application/json", 400},
		{`{"username":"a"} {"x":1}`, "application/json", 400},
		{`not json`, "application/json", 400},
		{`{"username":"a","password":"b"}`, "text/plain", 415},
		{`{"username":"` + strings.Repeat("a", 2<<20) + `"}`, "application/json", 413},
	}
	for _, c := range cases {
		r := httptest.NewRequest("POST", "/api/session", strings.NewReader(c.body))
		r.Host = panelHost
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", c.ctype)
		rec := httptest.NewRecorder()
		e.h.ServeHTTP(rec, r)
		if rec.Code != c.want {
			t.Errorf("%.40q (%s): %d, want %d", c.body, c.ctype, rec.Code, c.want)
		}
	}
	if rec := e.do(req{method: "GET", path: "/api/nope"}); rec.Code != 404 || errCode(t, rec) != "request.not_found" {
		t.Fatalf("unknown api path: %d", rec.Code)
	}
}

func TestSecretsAndPasswordsNeverLeak(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	if err := e.s.secrets.Set(ctx, "smtp.password", "canary-secret-value-123"); err != nil {
		t.Fatal(err)
	}
	cookie, csrf := e.login()
	var bodies bytes.Buffer
	for _, r := range []req{
		{method: "GET", path: "/api/session", cookie: cookie},
		{method: "GET", path: "/api/audit", cookie: cookie},
		{method: "GET", path: "/api/account/sessions", cookie: cookie},
		{method: "POST", path: "/api/session", origin: origin, body: `{"username":"admin","password":"canary-wrong-password"}`},
		{method: "DELETE", path: "/api/account/sessions", origin: origin, cookie: cookie, csrf: csrf},
	} {
		bodies.Write(e.do(r).Body.Bytes())
	}
	var auditDump bytes.Buffer
	rows, _ := e.s.db.R.Query(`SELECT actor || ip || action || target || result || details FROM audit_log`)
	for rows.Next() {
		var s string
		rows.Scan(&s)
		auditDump.WriteString(s)
	}
	rows.Close()
	for name, data := range map[string]string{"responses": bodies.String(), "logs": e.logs.String(), "audit": auditDump.String()} {
		for _, canary := range []string{"canary-secret-value-123", "canary-wrong-password", password} {
			if strings.Contains(data, canary) {
				t.Errorf("%s contain %q", name, canary)
			}
		}
	}
	for _, action := range []string{"auth.login"} {
		if !strings.Contains(auditDump.String(), action) {
			t.Errorf("audit lacks %s", action)
		}
	}
}

// Panel paths addressed to a site host or a bare IP must never reach the panel, directly or
// through a trusted proxy's X-Forwarded-Host.
func TestPanelPathsNotReachableOnSiteHosts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	paths := []string{
		"/api/health", "/api/session", "/api/sites", "/api/audit", "/api/update", "/api/update/check",
		"/api/onboarding", "/api/onboarding/checks", "/api/sites/s_0123456789abcdef0123/images",
		"/api/sites/s_0123456789abcdef0123/cloudflare/protection", "/assets/index-B7ukJ-sh.js",
		"/assets/app.js", "/setup", "/setup/step",
	}
	hosts := []struct {
		host, remote string
		headers      map[string]string
	}{
		{"customer.example.org", "", nil},
		{"203.0.113.10", "", nil},
		{"203.0.113.10:8080", "", nil},
		{"[2001:db8::1]:443", "", nil},
		{"customer.example.org", "", map[string]string{"X-Forwarded-Host": panelHost}},
		{"customer.example.org", "10.0.0.5:1", map[string]string{"X-Forwarded-Host": panelHost}},
	}
	for _, h := range hosts {
		for _, p := range paths {
			for _, method := range []string{"GET", "POST"} {
				rec := e.do(req{method: method, path: p, host: h.host, remote: h.remote, headers: h.headers,
					origin: origin, body: "{}"})
				if rec.Code != 404 {
					t.Errorf("%s %s host=%s remote=%s: %d %s", method, p, h.host, h.remote, rec.Code, rec.Body.String())
				}
				if strings.Contains(rec.Body.String(), "csrf_token") || strings.Contains(rec.Body.String(), "setup_required") {
					t.Errorf("%s %s host=%s leaked panel response", method, p, h.host)
				}
			}
		}
	}
}
