//go:build integration

// Integration tests against real Caddy and Traefik containers (`make itest`). Each proxy is
// started with a pre-existing third-party route that must survive every ZeroStack operation.
package proxy_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/caddy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/proxytest"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/traefik"
)

const (
	caddyImage   = "caddy:2.10"
	traefikImage = "traefik:v3.6"
	token        = "probe-token"
)

var publicIP = netip.MustParseAddr("203.0.113.10")

// Routing checks only; certificate validity is checked separately by the checker.
var tlsConfigInsecure = tls.Config{InsecureSkipVerify: true}

// originStub plays origin: it answers for any host and identifies the site to probes.
func originStub(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(manifest.ProbeHeader) == token {
			w.Header().Set(manifest.SiteHeader, "s_"+strings.Split(r.Host, ".")[0])
		}
		fmt.Fprintf(w, "origin:%s", r.Host)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// formsStub plays the forms listener; its body echoes the host and forwarded address headers.
func formsStub(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_zerostack/close" {
			w.Header().Set("Connection", "close")
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, "busy")
			return
		}
		fmt.Fprintf(w, "forms:%s xff=%s cf=%s path=%s", r.Host, r.Header.Get("X-Forwarded-For"), r.Header.Get("CF-Connecting-IP"), r.URL.Path)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return ln.Addr().(*net.TCPAddr).Port
}

// docker runs a docker command and returns the last line of its output (e.g. the container
// id after "docker run -d", which may first print image pull progress).
func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func dockerPort(t *testing.T, container, port string) int {
	t.Helper()
	_, portText, err := net.SplitHostPort(docker(t, "port", container, port))
	if err != nil {
		t.Fatalf("docker port %s %s: %v", container, port, err)
	}
	n, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatalf("docker port %s %s: %v", container, port, err)
	}
	return n
}

func requireDocker(t *testing.T) {
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Skip("docker not available")
	}
}

func eventually(t *testing.T, what string, timeout time.Duration, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// through sends a request to the proxy for host (TLS not verified: routing only).
func through(addr, host string) (int, string) {
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, n, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, n, addr)
		},
		TLSClientConfig: &tlsConfigInsecure,
	}}
	res, err := c.Get("https://" + host + "/")
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// throughPath sends one GET for host and path through the proxy, with optional extra headers.
func throughPath(addr, host, path string, headers map[string]string) (int, string) {
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, n, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, n, addr)
		},
		TLSClientConfig: &tlsConfigInsecure,
	}}
	req, _ := http.NewRequest(http.MethodGet, "https://"+host+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

// formsChecks verifies the forms path routing and forwarded headers through a real proxy.
func formsChecks(t *testing.T, addr, siteHost, previewHost string) {
	t.Helper()
	forms := func() (int, string) { return throughPath(addr, siteHost, "/_zerostack/form-helper.js", nil) }
	origin := func() (int, string) { return throughPath(addr, siteHost, "/index.html", nil) }
	if code, body := origin(); code != 200 || !strings.HasPrefix(body, "origin:") {
		t.Fatalf("origin path: %d %q", code, body)
	}
	if code, body := forms(); code != 200 || !strings.HasPrefix(body, "forms:"+siteHost) || !strings.Contains(body, "path=/_zerostack/form-helper.js") {
		t.Fatalf("forms path: %d %q", code, body)
	}
	if code, body := throughPath(addr, siteHost, "/_zerostack/form/token", nil); code != 200 || !strings.HasPrefix(body, "forms:") {
		t.Fatalf("nested forms path: %d %q", code, body)
	}
	if code, body := throughPath(addr, siteHost, "/other/_zerostack/x", nil); code != 200 || !strings.HasPrefix(body, "origin:") {
		t.Fatalf("non-prefix path went to forms: %d %q", code, body)
	}
	// Preview host must stay on origin for the same path.
	if code, body := throughPath(addr, previewHost, "/_zerostack/form-helper.js", nil); code != 200 || !strings.HasPrefix(body, "origin:") {
		t.Fatalf("preview host routed to forms: %d %q", code, body)
	}
	// A forged X-Forwarded-For must not become the address the forms listener sees; the real
	// peer address is the right-most hop and Cloudflare's header is passed through intact.
	code, body := throughPath(addr, siteHost, "/_zerostack/form-helper.js", map[string]string{
		"X-Forwarded-For":  "198.51.100.99",
		"CF-Connecting-IP": "203.0.113.200",
	})
	if code != 200 {
		t.Fatalf("forged headers request: %d %q", code, body)
	}
	xff := ""
	if i := strings.Index(body, "xff="); i >= 0 {
		rest := body[i+4:]
		xff, _, _ = strings.Cut(rest, " cf=")
	}
	if xff == "" {
		t.Fatalf("proxy sent no X-Forwarded-For: %q", body)
	}
	if xff == "198.51.100.99" {
		t.Fatalf("forged X-Forwarded-For passed as the only hop: %q", body)
	}
	hops := strings.Split(xff, ",")
	lastHop := strings.TrimSpace(hops[len(hops)-1])
	if lastHop == "198.51.100.99" {
		t.Fatalf("forged X-Forwarded-For is the right-most hop: %q", body)
	}
	if _, err := netip.ParseAddr(lastHop); err != nil {
		t.Fatalf("proxy X-Forwarded-For right-most hop is not an address: %q", body)
	}
	if !strings.Contains(body, "cf=203.0.113.200") {
		t.Fatalf("CF-Connecting-IP was not passed through: %q", body)
	}
	// An upstream response carrying Connection: close is relayed without breaking the proxy.
	if code, body := throughPath(addr, siteHost, "/_zerostack/close", nil); code != http.StatusTooManyRequests || body != "busy" {
		t.Fatalf("Connection: close response: %d %q", code, body)
	}
	if code, body := forms(); code != 200 || !strings.HasPrefix(body, "forms:") {
		t.Fatalf("request after Connection: close failed: %d %q", code, body)
	}
}

func checker(addr string, roots *x509.CertPool) *proxy.Checker {
	c := proxy.NewChecker([]netip.Addr{publicIP}, addr, roots, token)
	c.LookupIP = func(context.Context, string) ([]netip.Addr, error) { return []netip.Addr{publicIP}, nil }
	return c
}

func TestCaddy(t *testing.T) {
	requireDocker(t)
	originPort := originStub(t)
	formsPort := formsStub(t)
	upstream := fmt.Sprintf("host.docker.internal:%d", originPort)
	formsURL := fmt.Sprintf("http://host.docker.internal:%d", formsPort)
	cfg := map[string]any{
		"admin": map[string]any{"listen": "0.0.0.0:2019", "origins": []string{"127.0.0.1"}},
		"apps": map[string]any{
			"http": map[string]any{"servers": map[string]any{"srv0": map[string]any{
				"listen": []string{":443"},
				"routes": []any{map[string]any{
					"@id":    "other-app",
					"match":  []any{map[string]any{"host": []string{"app.example.org"}}},
					"handle": []any{map[string]any{"handler": "static_response", "body": "third-party app"}},
				}},
			}}},
			"tls": map[string]any{"automation": map[string]any{"policies": []any{map[string]any{
				"issuers": []any{map[string]any{"module": "internal"}},
			}}}},
		},
	}
	dir := t.TempDir()
	b, _ := json.Marshal(cfg)
	os.WriteFile(filepath.Join(dir, "config.json"), b, 0o644)
	id := docker(t, "run", "-d", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-p", "127.0.0.1::2019", "-p", "127.0.0.1::443",
		"-v", dir+":/cfg:ro", caddyImage, "caddy", "run", "--config", "/cfg/config.json")
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", id).Run() })
	adminPort := dockerPort(t, id, "2019")
	httpsPort := dockerPort(t, id, "443")

	admin := fmt.Sprintf("http://127.0.0.1:%d", adminPort)
	eventually(t, "caddy admin", 30*time.Second, func() bool {
		res, err := http.Get(admin + "/config/")
		if err == nil {
			res.Body.Close()
		}
		return err == nil && res.StatusCode == 200
	})
	thirdParty := func() string {
		res, err := http.Get(admin + "/id/other-app")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	before := thirdParty()

	p, err := caddy.New(admin, "srv0", upstream)
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = formsURL
	ctx := context.Background()
	httpsAddr := fmt.Sprintf("127.0.0.1:%d", httpsPort)
	route := proxy.Route{Site: "s_alpha", Domains: []string{"alpha.example.com", "www.alpha.example.com"}}
	preview := proxy.Route{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}}
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	if ok, err := p.Inspect(ctx, route); !ok || err != nil {
		t.Fatalf("inspect: %v %v", ok, err)
	}
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatalf("idempotent apply: %v", err)
	}
	eventually(t, "alpha routed", 20*time.Second, func() bool {
		code, body := through(httpsAddr, "alpha.example.com")
		return code == 200 && body == "origin:alpha.example.com"
	})
	eventually(t, "forms path routed", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "forms:alpha.example.com")
	})
	eventually(t, "preview routed", 30*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "p.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "origin:")
	})
	formsChecks(t, httpsAddr, "alpha.example.com", "p.example.com")
	// Turning forms off removes the forms path again; turning it back restores it.
	p.FormsUpstream = ""
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "forms path removed", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "origin:")
	})
	if ok, err := p.Inspect(ctx, route); !ok || err != nil {
		t.Fatalf("inspect after disabling forms: %v %v", ok, err)
	}
	p.FormsUpstream = formsURL
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "forms path restored", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "forms:alpha.example.com")
	})
	if code, body := through(httpsAddr, "app.example.org"); body != "third-party app" {
		t.Fatalf("third-party route broken: %d %q", code, body)
	}

	// Real TLS state with Caddy's internal CA as the trusted root.
	res, _ := http.Get(admin + "/pki/ca/local")
	var ca struct {
		Root string `json:"root_certificate"`
	}
	json.NewDecoder(res.Body).Decode(&ca)
	res.Body.Close()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM([]byte(ca.Root))
	c := checker(httpsAddr, roots)
	eventually(t, "TLS ready", 30*time.Second, func() bool {
		st := c.Check(ctx, "alpha.example.com", "s_alpha")
		return st.TLS == proxy.TLSReady && st.Routed
	})
	if st := checker(httpsAddr, nil).Check(ctx, "alpha.example.com", "s_alpha"); st.TLS != proxy.TLSPending || !st.Routed {
		t.Fatalf("untrusted CA must report pending, not ready: %+v", st)
	}

	testOwnCertificate(t, p, httpsAddr, route, func() {
		if after := thirdParty(); after != before {
			t.Fatalf("third-party route changed by a certificate:\nbefore %s\nafter  %s", before, after)
		}
	})

	// Change domains, then remove a site: only ZeroStack's routes change.
	route.Domains = []string{"alpha.example.net"}
	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "domain change", 20*time.Second, func() bool {
		code, _ := through(httpsAddr, "alpha.example.com")
		code2, body := through(httpsAddr, "alpha.example.net")
		return code != 200 && code2 == 200 && body == "origin:alpha.example.net"
	})
	if code, _ := through(httpsAddr, "beta.example.com"); code == 200 {
		t.Fatal("removed site still routed")
	}
	if after := thirdParty(); after != before {
		t.Fatalf("third-party route changed:\nbefore %s\nafter  %s", before, after)
	}

	// Caddy restarted without its runtime changes: reconcile restores the routes. Docker
	// assigns new loopback ports when an ephemeral port mapping is restarted.
	docker(t, "restart", id)
	adminPort = dockerPort(t, id, "2019")
	httpsPort = dockerPort(t, id, "443")
	admin = fmt.Sprintf("http://127.0.0.1:%d", adminPort)
	httpsAddr = fmt.Sprintf("127.0.0.1:%d", httpsPort)
	eventually(t, "caddy back", 30*time.Second, func() bool {
		res, err := http.Get(admin + "/config/")
		if err == nil {
			res.Body.Close()
		}
		return err == nil
	})
	p, err = caddy.New(admin, "srv0", upstream)
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = formsURL
	if ok, _ := p.Inspect(ctx, route); ok {
		t.Log("caddy kept the routes across restart (autosave)")
	}
	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "restored after restart", 20*time.Second, func() bool {
		code, _ := through(httpsAddr, "alpha.example.net")
		return code == 200
	})
}

func TestTraefik(t *testing.T) {
	requireDocker(t)
	originPort := originStub(t)
	formsPort := formsStub(t)
	dir := t.TempDir()
	upstream := fmt.Sprintf("http://host.docker.internal:%d", originPort)
	formsURL := fmt.Sprintf("http://host.docker.internal:%d", formsPort)
	third := fmt.Sprintf("http:\n  routers:\n    other-app:\n      rule: \"Host(`app.example.org`)\"\n      entryPoints: [websecure]\n      service: other-app\n      tls: {}\n  services:\n    other-app:\n      loadBalancer:\n        servers:\n          - url: %q\n", upstream)
	os.WriteFile(filepath.Join(dir, "other-app.yml"), []byte(third), 0o644)

	id := docker(t, "run", "-d", "--rm", "--add-host", "host.docker.internal:host-gateway",
		"-p", "127.0.0.1::8080", "-p", "127.0.0.1::443",
		"-v", dir+":/dyn", traefikImage,
		"--providers.file.directory=/dyn", "--providers.file.watch=true",
		"--entrypoints.websecure.address=:443", "--api.insecure=true", "--log.level=ERROR")
	t.Cleanup(func() { exec.Command("docker", "rm", "-f", id).Run() })
	apiPort := dockerPort(t, id, "8080")
	httpsPort := dockerPort(t, id, "443")
	api := fmt.Sprintf("http://127.0.0.1:%d", apiPort)
	httpsAddr := fmt.Sprintf("127.0.0.1:%d", httpsPort)
	eventually(t, "traefik api", 30*time.Second, func() bool {
		res, err := http.Get(api + "/api/http/routers/other-app@file")
		if err == nil {
			res.Body.Close()
		}
		return err == nil && res.StatusCode == 200
	})

	p, err := traefik.New(dir, []string{"websecure"}, "", upstream, api)
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = formsURL
	ctx := context.Background()
	// Many domains make the site's own rule long; the forms path must still win.
	route := proxy.Route{Site: "s_alpha", Domains: []string{"alpha.example.com", "www.alpha.example.com"}}
	for i := range 8 {
		route.Domains = append(route.Domains, fmt.Sprintf("another-name-%d.alpha.example.com", i))
	}
	preview := proxy.Route{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}}
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "router loaded", 30*time.Second, func() bool { ok, _ := p.Inspect(ctx, route); return ok })
	eventually(t, "alpha routed", 20*time.Second, func() bool {
		code, body := through(httpsAddr, "www.alpha.example.com")
		return code == 200 && body == "origin:www.alpha.example.com"
	})
	eventually(t, "forms path routed", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "forms:alpha.example.com")
	})
	eventually(t, "preview routed", 30*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "p.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "origin:")
	})
	formsChecks(t, httpsAddr, "alpha.example.com", "p.example.com")
	// Turning forms off removes the forms router and service; turning it back restores them.
	p.FormsUpstream = ""
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "forms path removed", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "origin:")
	})
	if ok, err := p.Inspect(ctx, route); !ok || err != nil {
		t.Fatalf("inspect after disabling forms: %v %v", ok, err)
	}
	p.FormsUpstream = formsURL
	if err := p.Apply(ctx, []proxy.Route{route, {Site: "s_beta", Domains: []string{"beta.example.com"}}, preview}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "forms path restored", 20*time.Second, func() bool {
		code, body := throughPath(httpsAddr, "alpha.example.com", "/_zerostack/form-helper.js", nil)
		return code == 200 && strings.HasPrefix(body, "forms:alpha.example.com")
	})
	if code, body := through(httpsAddr, "app.example.org"); code != 200 || body != "origin:app.example.org" {
		t.Fatalf("third-party router broken: %d %q", code, body)
	}
	// Traefik's default certificate is not valid for the domain: pending, but routed.
	if st := checker(httpsAddr, nil).Check(ctx, "alpha.example.com", "s_alpha"); st.TLS != proxy.TLSPending || !st.Routed {
		t.Fatalf("state: %+v", st)
	}

	testOwnCertificate(t, p, httpsAddr, route, func() {
		if code, body := through(httpsAddr, "app.example.org"); code != 200 || body != "origin:app.example.org" {
			t.Fatalf("third-party router broken by a certificate: %d %q", code, body)
		}
	})

	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "beta removed", 20*time.Second, func() bool { code, _ := through(httpsAddr, "beta.example.com"); return code == 404 })
	if b, _ := os.ReadFile(filepath.Join(dir, "other-app.yml")); string(b) != third {
		t.Fatal("third-party file changed")
	}
	// A reader that loops while files are rewritten never sees partial JSON.
	stop := make(chan struct{})
	bad := make(chan string, 1)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if b, err := os.ReadFile(filepath.Join(dir, "zerostack-s_alpha.yml")); err == nil && !json.Valid(b) {
				select {
				case bad <- string(b):
				default:
				}
			}
		}
	}()
	for i := range 50 {
		route.Domains = []string{fmt.Sprintf("alpha%d.example.com", i)}
		p.Apply(ctx, []proxy.Route{route})
	}
	close(stop)
	select {
	case b := <-bad:
		t.Fatalf("partial file observed: %q", b)
	default:
	}
}

// testOwnCertificate installs, replaces and removes a certificate of ZeroStack's own for the first
// domain of route. The others keep what the proxy has for them.
func testOwnCertificate(t *testing.T, p proxy.Provider, addr string, route proxy.Route, thirdPartyOK func()) {
	t.Helper()
	ctx := context.Background()
	c := checker(addr, nil)
	covered, other := route.Domains[0], route.Domains[1]
	before, err := c.Served(ctx, covered)
	if err != nil {
		t.Fatal(err)
	}
	var last *x509.Certificate
	for range 2 { // install, then replace
		cert := proxytest.Certificate(t, covered)
		last, _ = cert.Leaf()
		route.Cert = &cert
		for range 2 { // idempotent
			if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
				t.Fatal(err)
			}
		}
		eventually(t, "own certificate served", 30*time.Second, func() bool {
			leaf, err := c.Served(ctx, covered)
			return err == nil && leaf.Equal(last)
		})
		if st := c.CheckCert(ctx, covered, route.Site, last); st.TLS != proxy.TLSReady || !st.Routed {
			t.Fatalf("own certificate: %+v", st)
		}
		if st := c.Check(ctx, covered, route.Site); st.TLS != proxy.TLSPending {
			t.Fatalf("an unknown issuer must stay pending: %+v", st)
		}
		if leaf, err := c.Served(ctx, other); err != nil || leaf.Equal(last) {
			t.Fatalf("certificate used for a name it does not cover: %v", err)
		}
		thirdPartyOK()
	}
	route.Cert = nil
	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "own certificate gone", 30*time.Second, func() bool {
		leaf, err := c.Served(ctx, covered)
		return err == nil && !leaf.Equal(last) && leaf.Issuer.String() == before.Issuer.String()
	})
	thirdPartyOK()
}
