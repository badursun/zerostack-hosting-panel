package origin

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

type fixture struct {
	t     testing.TB
	dir   string
	store *testsite.Store
	srv   *Server
}

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newFixture(t testing.TB, opt testsite.Options) *fixture {
	t.Helper()
	dir := t.TempDir()
	st, err := testsite.Build(dir, opt)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: dir, store: st}
	f.srv = f.newServer()
	return f
}

func (f *fixture) newServer() *Server {
	cfg := &config.Config{DataDir: f.dir, OriginReload: time.Second}
	srv, err := New(cfg, quietLogger())
	if err != nil {
		f.t.Fatal(err)
	}
	srv.Reload(true)
	return srv
}

// do sends a request straight to the handler (no client-side path normalization).
func (f *fixture) do(method, host, target string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	req.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(rec, req)
	return rec
}

func (f *fixture) publish(site string, files map[string][]byte) {
	f.t.Helper()
	if err := f.store.Publish(site, files, nil, manifest.StateActive); err != nil {
		f.t.Fatal(err)
	}
	if err := f.store.WriteManifest(); err != nil {
		f.t.Fatal(err)
	}
	f.srv.Reload(true)
}

func decode(t testing.TB, enc string, b []byte) []byte {
	t.Helper()
	var r io.Reader
	switch enc {
	case "":
		return b
	case "br":
		r = brotli.NewReader(bytes.NewReader(b))
	case "gzip":
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r = zr
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestHostsStatesAndPages(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	alphaIndex := f.store.Files[testsite.Alpha]["/index.html"]
	cases := []struct {
		name, host string
		code       int
		location   string
	}{
		{"known", "alpha.example.com", 200, ""},
		{"upper case and port", "ALPHA.Example.com:8080", 200, ""},
		{"trailing dot", "alpha.example.com.", 200, ""},
		{"unknown host", "unknown.example.com", 404, ""},
		{"ip literal", "203.0.113.7", 404, ""},
		{"ipv6 literal", "[2001:db8::1]:80", 404, ""},
		{"empty host", "", 404, ""},
		{"www alias", "www.alpha.example.com", 301, "https://alpha.example.com/?a=1"},
		{"suspended", "off.example.com", 503, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := f.do("GET", c.host, "/?a=1")
			if rec.Code != c.code {
				t.Fatalf("code %d, want %d", rec.Code, c.code)
			}
			if c.location != "" && rec.Header().Get("Location") != c.location {
				t.Fatalf("location %q", rec.Header().Get("Location"))
			}
			if c.code == 200 && !bytes.Equal(rec.Body.Bytes(), alphaIndex) {
				t.Fatal("wrong body")
			}
			if c.code == 404 || c.code == 503 {
				if rec.Header().Get("Cache-Control") != "no-store" {
					t.Fatalf("built-in page must be no-store, got %q", rec.Header().Get("Cache-Control"))
				}
				if bytes.Contains(rec.Body.Bytes(), []byte("alpha")) {
					t.Fatal("built-in page leaks site content")
				}
			}
		})
	}
}

func TestSuspendedPage(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	for _, method := range []string{"GET", "HEAD"} {
		for _, p := range []string{"/", "/index.html", "/anything/else.css"} {
			rec := f.do(method, testsite.OffHost, p)
			if rec.Code != 503 || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%s %s: %d %q", method, p, rec.Code, rec.Header().Get("Cache-Control"))
			}
			if method == "HEAD" && rec.Body.Len() != 0 {
				t.Fatal("HEAD with body")
			}
		}
	}
	body := f.do("GET", testsite.OffHost, "/").Body.String()
	if len(body) > 2048 {
		t.Fatalf("503 page too large: %d bytes", len(body))
	}
	for _, s := range []string{"Service Unavailable", "This website is temporarily unavailable."} {
		if !strings.Contains(body, s) {
			t.Fatalf("503 page missing %q", s)
		}
	}
	for _, forbidden := range []string{"http://", "https://", "<script", "<img", "<link", "src=", "@import", "suspended site"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("503 page contains %q", forbidden)
		}
	}

	f.store.SetState(testsite.Off, manifest.StateActive)
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(false)
	if rec := f.do("GET", testsite.OffHost, "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "suspended site") {
		t.Fatalf("resumed site not served: %d", rec.Code)
	}
}

func TestPathsRedirectsAndNotFound(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	cases := []struct {
		host, target string
		code         int
		location     string
		bodyHas      string
	}{
		{testsite.AlphaHost, "/", 200, "", "<h1>Alpha</h1>"},
		{testsite.AlphaHost, "/index.html", 200, "", "<h1>Alpha</h1>"},
		{testsite.AlphaHost, "/about", 301, "/about/", ""},
		{testsite.AlphaHost, "/about?x=1", 301, "/about/?x=1", ""},
		{testsite.AlphaHost, "/about/", 200, "", "About Alpha"},
		// An extensionless address is served from its .html file, with no redirect.
		{testsite.AlphaHost, "/hakkimizda", 200, "", "Hakkimizda"},
		{testsite.AlphaHost, "/hakkimizda?x=1", 200, "", "Hakkimizda"},
		{testsite.AlphaHost, "/hakkimizda.html", 200, "", "Hakkimizda"},
		{testsite.AlphaHost, "/Hakkimizda", 301, "/hakkimizda", ""},
		{testsite.AlphaHost, "/hakkimizda/", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/hakkimizda.asp", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/hakkimizda.asp?id=3", 301, "/hakkimizda.html?id=3", ""},
		// A rule for an exact query: the query does not go along; another query is not matched.
		{testsite.AlphaHost, "/haber.asp?id=7", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/HABER.asp?id=7", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/haber.asp?id=8", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/haber.asp", 404, "", "alpha custom 404"},
		// The parameters of the query in any order; a missing or extra one is another address.
		{testsite.AlphaHost, "/urun.asp?id=3&lang=tr", 301, "/about/", ""},
		{testsite.AlphaHost, "/urun.asp?lang=tr&id=3", 301, "/about/", ""},
		{testsite.AlphaHost, "/urun.asp?id=3", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/urun.asp?id=3&lang=tr&x=1", 404, "", "alpha custom 404"},
		// Parameters added when a link is shared do not make another address.
		{testsite.AlphaHost, "/haber.asp?id=7&fbclid=IwAR0", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/haber.asp?utm_source=mail&id=7&UTM_medium=x", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/Haber.asp?gclid=1&id=7", 301, "/hakkimizda.html", ""},
		{testsite.AlphaHost, "/urun.asp?fbclid=1&lang=tr&id=3", 301, "/about/", ""},
		{testsite.AlphaHost, "/haber.asp?id=8&fbclid=1", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/haber.asp?fbclid=1", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/hakkimizda.asp?fbclid=1", 301, "/hakkimizda.html?fbclid=1", ""},
		{testsite.AlphaHost, "/old/", 301, "/about/", ""},
		{testsite.AlphaHost, "/external", 308, "https://www.example.org/x", ""},
		{testsite.AlphaHost, "/a//b/../c", 400, "", ""},
		{testsite.AlphaHost, "//css//style.css", 301, "/css/style.css", ""},
		{testsite.AlphaHost, "/./index.html", 301, "/index.html", ""},
		{testsite.AlphaHost, "/missing.html", 404, "", "alpha custom 404"},
		{testsite.AlphaHost, "/Index.html", 301, "/index.html", ""},
		{testsite.AlphaHost, "/OLD/?x=1", 301, "/about/?x=1", ""},
		{testsite.BetaHost, "/Secret-Alpha.html", 404, "", ""},
		{testsite.AlphaHost, "/css/", 404, "", "alpha custom 404"},
		{testsite.BetaHost, "/missing.html", 404, "", "Not Found"},
		{testsite.AlphaHost, "/secret-beta.html", 404, "", ""},
		{testsite.BetaHost, "/about/", 404, "", ""},
	}
	for _, c := range cases {
		rec := f.do("GET", c.host, c.target)
		if rec.Code != c.code {
			t.Errorf("%s%s: code %d, want %d", c.host, c.target, rec.Code, c.code)
			continue
		}
		if c.location != "" && rec.Header().Get("Location") != c.location {
			t.Errorf("%s%s: location %q, want %q", c.host, c.target, rec.Header().Get("Location"), c.location)
		}
		if c.bodyHas != "" && !strings.Contains(rec.Body.String(), c.bodyHas) {
			t.Errorf("%s%s: body lacks %q", c.host, c.target, c.bodyHas)
		}
	}
}

func TestMethods(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH", "OPTIONS", "TRACE", "PROPFIND"} {
		rec := f.do(m, testsite.AlphaHost, "/index.html")
		if rec.Code != 405 || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s: %d allow=%q", m, rec.Code, rec.Header().Get("Allow"))
		}
	}
	head := f.do("HEAD", testsite.AlphaHost, "/css/style.css")
	get := f.do("GET", testsite.AlphaHost, "/css/style.css")
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
		t.Fatalf("HEAD mismatch: %d len=%d cl=%q/%q", head.Code, head.Body.Len(), head.Header().Get("Content-Length"), get.Header().Get("Content-Length"))
	}
}

func TestSiteIsolation(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	alpha, beta := f.store.Files[testsite.Alpha], f.store.Files[testsite.Beta]
	for p, want := range alpha {
		rec := f.do("GET", testsite.BetaHost, p)
		if rec.Code == 200 {
			if _, ok := beta[p]; !ok || bytes.Equal(rec.Body.Bytes(), want) {
				t.Errorf("beta host served alpha's %s", p)
			}
		}
	}
	for p := range beta {
		if _, shared := alpha[p]; shared {
			continue
		}
		if rec := f.do("GET", testsite.AlphaHost, p); rec.Code == 200 {
			t.Errorf("alpha host served beta's %s", p)
		}
	}
}

func TestTraversalCorpus(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	// A file outside the content store that must never be reachable.
	secret := filepath.Join(f.dir, "secret.txt")
	if err := os.WriteFile(secret, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	corpus := []string{
		"/../secret.txt", "/../../secret.txt", "/%2e%2e/secret.txt", "/%2E%2E/%2E%2E/secret.txt",
		"/%252e%252e/secret.txt", "/..%2fsecret.txt", "/..%5csecret.txt", "/%5c..%5csecret.txt",
		"/index.html%00.png", "/a%00", "/%c0%ae%c0%ae/secret.txt", "/%ff", "/..;/secret.txt",
		"/./../secret.txt", "/css/../../secret.txt", "/content/manifest.json", "/manifest.json",
		"/sites/s_alpha/objects", "/../content/manifest.json", "/.%2e/secret.txt",
	}
	for _, target := range corpus {
		rec := f.do("GET", testsite.AlphaHost, target)
		if strings.Contains(rec.Body.String(), "TOP-SECRET") || strings.Contains(rec.Body.String(), `"hosts"`) {
			t.Errorf("%s leaked data (code %d)", target, rec.Code)
		}
		if rec.Code == 200 {
			t.Errorf("%s: unexpected 200", target)
		}
	}
	// Raw backslash in the path (not encodable through NewRequest's URL parser).
	req := httptest.NewRequest("GET", "/", nil)
	req.Host = testsite.AlphaHost
	req.URL.Path = `/..\secret.txt`
	rec := httptest.NewRecorder()
	f.srv.Handler().ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Errorf("backslash: %d", rec.Code)
	}
}

func TestContentStoreTampering(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	ix, err := f.srv.h.files.LoadIndex(testsite.Alpha, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Replace one object with a symlink pointing outside the content root.
	outside := filepath.Join(f.dir, "outside.txt")
	os.WriteFile(outside, []byte("OUTSIDE"), 0o600)
	e := ix.Files["/tiny.txt"]
	obj := filepath.Join(f.store.Dir, filepath.FromSlash(content.ObjectPath(testsite.Alpha, e.SHA256)))
	os.Remove(obj)
	if err := os.Symlink(outside, obj); err != nil {
		t.Fatal(err)
	}
	rec := f.do("GET", testsite.AlphaHost, "/tiny.txt")
	if rec.Code == 200 || strings.Contains(rec.Body.String(), "OUTSIDE") {
		t.Fatalf("symlink escape served: %d %q", rec.Code, rec.Body.String())
	}
	// Truncate another object: size mismatch must not be served.
	e = ix.Files["/js/legacy.js"]
	obj = filepath.Join(f.store.Dir, filepath.FromSlash(content.ObjectPath(testsite.Alpha, e.SHA256)))
	os.WriteFile(obj, []byte("short"), 0o644)
	if rec := f.do("GET", testsite.AlphaHost, "/js/legacy.js"); rec.Code != 503 {
		t.Fatalf("truncated object: %d", rec.Code)
	}
	// Missing derivative falls back to identity.
	e = ix.Files["/css/style.css"]
	os.Remove(filepath.Join(f.store.Dir, filepath.FromSlash(content.DerivedPath(testsite.Alpha, e.SHA256, "br"))))
	rec = f.do("GET", testsite.AlphaHost, "/css/style.css", "Accept-Encoding", "br")
	if rec.Code != 200 || rec.Header().Get("Content-Encoding") != "" || !bytes.Equal(rec.Body.Bytes(), f.store.Files[testsite.Alpha]["/css/style.css"]) {
		t.Fatalf("missing derivative: %d enc=%q", rec.Code, rec.Header().Get("Content-Encoding"))
	}
}

func TestPlantedSymlinkInsideObjectsRefused(t *testing.T) {
	// Symlink to a same-size regular file inside objects/: os.Root would follow it, so
	// the reader must refuse the link itself.
	t.Run("symlink inside", func(t *testing.T) {
		f := newFixture(t, testsite.Options{})
		ix, err := f.srv.h.files.LoadIndex(testsite.Alpha, 1)
		if err != nil {
			t.Fatal(err)
		}
		e := ix.Files["/tiny.txt"]
		obj := filepath.Join(f.store.Dir, filepath.FromSlash(content.ObjectPath(testsite.Alpha, e.SHA256)))
		decoy := filepath.Join(filepath.Dir(obj), "decoy")
		if err := os.WriteFile(decoy, []byte("EVIL\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(obj); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("decoy", obj); err != nil {
			t.Fatal(err)
		}
		rec := f.do("GET", testsite.AlphaHost, "/tiny.txt")
		if rec.Code != 503 || strings.Contains(rec.Body.String(), "EVIL") {
			t.Fatalf("planted symlink served: %d %q", rec.Code, rec.Body.String())
		}
	})
}

// Hard links inside objects/ are allowed on purpose: backup tools make them and refusing
// them would take every site offline. Only symbolic links are refused (see the test above).
func TestHardlinkInsideObjectsIsServed(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	ix, err := f.srv.h.files.LoadIndex(testsite.Alpha, 1)
	if err != nil {
		t.Fatal(err)
	}
	e := ix.Files["/tiny.txt"]
	obj := filepath.Join(f.store.Dir, filepath.FromSlash(content.ObjectPath(testsite.Alpha, e.SHA256)))
	decoy := filepath.Join(filepath.Dir(obj), "decoy")
	if err := os.WriteFile(decoy, []byte("EVIL\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(obj); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(decoy, obj); err != nil {
		t.Skipf("hard links unsupported here: %v", err)
	}
	rec := f.do("GET", testsite.AlphaHost, "/tiny.txt")
	if rec.Code != 200 || rec.Body.String() != "EVIL\n" {
		t.Fatalf("hard link inside objects: %d %q", rec.Code, rec.Body.String())
	}
}

// Panel paths requested from a site host are served by origin as ordinary site paths (404
// when the site has no such file); they never reach the panel or its bundle/API. Every kind of
// host is checked: active sites, a redirect alias, a suspended site, unknown hosts and the
// panel host itself.
func TestPanelPathsOnSiteHostsNeverReachPanel(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	paths := []string{
		"/api/health", "/api/session", "/api/sites", "/api/audit", "/api/update", "/api/update/check",
		"/api/onboarding", "/api/onboarding/checks", "/api/sites/s_alpha/images",
		"/api/sites/s_alpha/cloudflare/protection", "/assets/index-B7ukJ-sh.js", "/setup", "/setup/step",
	}
	panelContent := func(body string) bool {
		return strings.Contains(body, "setup_required") || strings.Contains(body, "csrf_token") ||
			strings.Contains(body, "/assets/index-") || strings.Contains(body, "ZeroStack")
	}
	for _, host := range []string{testsite.AlphaHost, testsite.BetaHost} {
		for _, p := range paths {
			for _, method := range []string{"GET", "HEAD"} {
				rec := f.do(method, host, p)
				if rec.Code != 404 {
					t.Errorf("origin %s %s %s: %d", method, host, p, rec.Code)
				}
				if panelContent(rec.Body.String()) {
					t.Errorf("origin %s %s served panel content: %q", method, host, rec.Body.String()[:min(rec.Body.Len(), 120)])
				}
			}
		}
	}
	// A redirect alias sends every path to the primary host, where it is an ordinary 404.
	for _, p := range paths {
		rec := f.do("GET", testsite.AlphaWWW, p)
		if rec.Code != 301 || rec.Header().Get("Location") != "https://"+testsite.AlphaHost+p {
			t.Errorf("redirect alias %s: %d %q", p, rec.Code, rec.Header().Get("Location"))
		}
		if panelContent(rec.Body.String()) {
			t.Errorf("redirect alias %s served panel content", p)
		}
	}
	// A suspended site answers 503 for every path and leaks nothing about the panel.
	for _, p := range paths {
		rec := f.do("GET", testsite.OffHost, p)
		if rec.Code != 503 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("suspended site %s: %d %q", p, rec.Code, rec.Header().Get("Cache-Control"))
		}
		if panelContent(rec.Body.String()) {
			t.Errorf("suspended site %s served panel content", p)
		}
	}
	// Unknown hosts and IP literals, and the panel host (which is not a published site).
	for _, host := range []string{"unknown.example.com", "203.0.113.10", "panel.example.com"} {
		for _, p := range paths {
			rec := f.do("GET", host, p)
			if rec.Code != 404 {
				t.Errorf("origin %s %s: %d", host, p, rec.Code)
			}
			if panelContent(rec.Body.String()) {
				t.Errorf("origin %s %s served panel content", host, p)
			}
		}
	}
}
