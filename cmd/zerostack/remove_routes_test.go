package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/traefik"
)

const testPanelRouteYAML = "http:\n" +
	"  routers:\n" +
	"    zero-panel:\n" +
	"      rule: Host(`panel.example.com`)\n" +
	"      entryPoints: [websecure]\n" +
	"      service: zero-panel\n" +
	"      tls: {}\n" +
	"  services:\n" +
	"    zero-panel:\n" +
	"      loadBalancer:\n" +
	"        servers:\n" +
	"          - url: \"http://zerostack-control:8080\"\n"

// unreachableAddr keeps a listener open that closes each connection right away, so the
// control health check fails without a closed-then-reused port.
func unreachableAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return ln.Addr().String()
}

func setProxyEnv(t *testing.T, proxyName, controlAddr string) {
	t.Helper()
	t.Setenv("ZEROSTACK_DATA_DIR", t.TempDir())
	t.Setenv("ZEROSTACK_PANEL_HOST", "panel.example.com")
	t.Setenv("ZEROSTACK_PROXY", proxyName)
	t.Setenv("ZEROSTACK_CONTROL_ADDR", controlAddr)
	t.Setenv("ZEROSTACK_ORIGIN_UPSTREAM", "http://zerostack-origin:8081")
	t.Setenv("ZEROSTACK_FORMS_UPSTREAM", "http://zerostack-control:8082")
	t.Setenv("ZEROSTACK_TRAEFIK_DIR", "")
	t.Setenv("ZEROSTACK_TRAEFIK_ENTRYPOINTS", "websecure")
	t.Setenv("ZEROSTACK_TRAEFIK_CERT_RESOLVER", "")
	t.Setenv("ZEROSTACK_CADDY_ADMIN", "")
	t.Setenv("ZEROSTACK_CADDY_SERVER", "srv0")
}

func makeTraefikRoutes(t *testing.T, dir string) {
	t.Helper()
	p, err := traefik.New(dir, []string{"websecure"}, "", "http://zerostack-origin:8081", "")
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = "http://zerostack-control:8082"
	if err := p.Apply(context.Background(), []proxy.Route{
		{Site: "s_a", Domains: []string{"a.example.com"}},
		{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}, NoForms: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, proxy.PanelRouteFile), []byte(testPanelRouteYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.yml"), []byte("http: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "zerostack-s_bad.yml"), []byte(`{"http":{"routers":{"other":{"rule":"Host(`+"`x`"+`)","service":"other"}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAdminRemoveRoutesTraefikListsThenRemovesWithYes(t *testing.T) {
	dir := t.TempDir()
	makeTraefikRoutes(t, dir)
	setProxyEnv(t, "traefik", unreachableAddr(t))
	t.Setenv("ZEROSTACK_TRAEFIK_DIR", dir)
	bad := filepath.Join(dir, "zerostack-s_bad.yml")
	other := filepath.Join(dir, "other.yml")

	var out, errOut bytes.Buffer
	code := adminRemoveRoutes([]string{"--verbose"}, nil, &out, &errOut)
	if code != 1 {
		t.Fatalf("without a terminal and --yes: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "pass --yes") {
		t.Fatalf("missing non-terminal message: %q", errOut.String())
	}
	for _, want := range []string{
		"remove", "zero-panel.yml", "skip", "zerostack-s_bad.yml", "written once by deploy/install.sh",
		"Restarting control", "ZeroStack routes in Traefik:",
		"could not check whether control is stopped",
		docURL("", "deploy/compose/traefik/README.md"), docURL("", "deploy/OPERATIONS.md#removing-zerostack"),
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("listing lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "dial tcp") || strings.Contains(out.String(), "connection refused") {
		t.Errorf("raw health error shown without --verbose in output:\n%s", out.String())
	}
	if !strings.Contains(errOut.String(), "control health check failed") {
		t.Errorf("--verbose did not show the raw health error:\n%s", errOut.String())
	}
	if _, err := os.Stat(filepath.Join(dir, proxy.PanelRouteFile)); err != nil {
		t.Fatal("panel route was removed without confirmation")
	}
	if _, err := os.Stat(filepath.Join(dir, "zerostack-s_a.yml")); err != nil {
		t.Fatal("site route was removed without confirmation")
	}

	out.Reset()
	errOut.Reset()
	code = adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("--yes: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "could not check whether control is stopped") {
		t.Errorf("missing control caveat when health cannot be probed:\n%s", out.String())
	}
	if strings.Contains(out.String(), "control health check failed") || strings.Contains(errOut.String(), "dial tcp") {
		t.Errorf("raw health error leaked without --verbose: out=%q err=%q", out.String(), errOut.String())
	}
	for _, want := range []string{"Removed", "zero-panel.yml", "Removed 4 of 4"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("removal output lacks %q:\n%s", want, out.String())
		}
	}
	for _, name := range []string{proxy.PanelRouteFile, "zerostack-origin.yml", "zerostack-s_a.yml", "zerostack-s_preview.yml"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still exists", name)
		}
	}
	if _, err := os.Stat(bad); err != nil {
		t.Errorf("skipped foreign route file removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("unrelated file removed: %v", err)
	}

	// Second run is idempotent: only the skipped file remains, nothing is removed.
	out.Reset()
	errOut.Reset()
	code = adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("second run: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Nothing to remove") {
		t.Fatalf("second run output: %s", out.String())
	}
}

func TestAdminRemoveRoutesRefusesWhileControlAnswers(t *testing.T) {
	dir := t.TempDir()
	makeTraefikRoutes(t, dir)
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health" || r.Host != "panel.example.com" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"status":"degraded"}`))
	}))
	defer health.Close()
	setProxyEnv(t, "traefik", health.Listener.Addr().String())
	t.Setenv("ZEROSTACK_TRAEFIK_DIR", dir)

	var out, errOut bytes.Buffer
	code := adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut)
	if code != 1 {
		t.Fatalf("code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "stop control") {
		t.Fatalf("missing stop-control message: %q", errOut.String())
	}
	if strings.Contains(out.String(), "Removed") {
		t.Fatalf("removed something while control was answering:\n%s", out.String())
	}
	for _, name := range []string{proxy.PanelRouteFile, "zerostack-origin.yml", "zerostack-s_a.yml", "zerostack-s_preview.yml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s was removed while control was answering: %v", name, err)
		}
	}
}

func TestAdminRemoveRoutesNoneAndStandalone(t *testing.T) {
	t.Setenv("ZEROSTACK_DATA_DIR", t.TempDir())
	t.Setenv("ZEROSTACK_PROXY", "none")
	t.Setenv("ZEROSTACK_CONTROL_ADDR", unreachableAddr(t))
	var out, errOut bytes.Buffer
	if code := adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut); code != 0 {
		t.Fatalf("none: code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "nothing to remove") {
		t.Fatalf("none output: %s", out.String())
	}

	t.Setenv("ZEROSTACK_PROXY", "caddy")
	t.Setenv("ZEROSTACK_ORIGIN_UPSTREAM", "http://origin:8081")
	t.Setenv("ZEROSTACK_CADDY_ADMIN", "http://caddy:2019")
	t.Setenv("ZEROSTACK_FORMS_UPSTREAM", "http://control:8082")
	out.Reset()
	errOut.Reset()
	if code := adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut); code != 0 {
		t.Fatalf("standalone: code=%d err=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Standalone installation") || !strings.Contains(out.String(), "docker compose down") {
		t.Fatalf("standalone output: %s", out.String())
	}
}

func TestAdminRemoveRoutesCaddyRemovesOnlyOwnIDs(t *testing.T) {
	var mu sync.Mutex
	routes := []map[string]any{
		{"@id": "zero-panel", "match": []any{map[string]any{"host": []string{"panel.example.com"}}}},
		{"@id": "zerostack-site-s_a"},
		{"@id": "other-route", "match": []any{map[string]any{"host": []string{"other.example.com"}}}},
	}
	certs := []map[string]any{{"@id": "zerostack-cert-s_a", "certificate": "c", "key": "k"}}
	admin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/config/apps/http/servers/srv0/routes":
			_ = json.NewEncoder(w).Encode(routes)
		case r.Method == http.MethodGet && r.URL.Path == "/config/apps/tls/certificates/load_pem":
			_ = json.NewEncoder(w).Encode(certs)
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/id/"):
			id := strings.TrimPrefix(r.URL.Path, "/id/")
			hit := false
			nr := routes[:0]
			for _, rt := range routes {
				if rt["@id"] == id {
					hit = true
					continue
				}
				nr = append(nr, rt)
			}
			routes = nr
			nc := certs[:0]
			for _, c := range certs {
				if c["@id"] == id {
					hit = true
					continue
				}
				nc = append(nc, c)
			}
			certs = nc
			if !hit {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer admin.Close()
	setProxyEnv(t, "caddy", unreachableAddr(t))
	t.Setenv("ZEROSTACK_CADDY_ADMIN", admin.URL)
	var out, errOut bytes.Buffer
	code := adminRemoveRoutes([]string{"--yes"}, nil, &out, &errOut)
	if code != 0 {
		t.Fatalf("caddy remove: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "the panel route (zero-panel) was written once") ||
		!strings.Contains(out.String(), "Removed zero-panel") ||
		!strings.Contains(out.String(), "Removed 3 of 3") ||
		!strings.Contains(out.String(), "ZeroStack routes in Caddy:") {
		t.Fatalf("caddy output:\n%s", out.String())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(routes) != 1 || routes[0]["@id"] != "other-route" {
		t.Fatalf("routes after removal: %+v", routes)
	}
	if len(certs) != 0 {
		t.Fatalf("certs after removal: %+v", certs)
	}
}

func TestDocRefFollowsReleaseTags(t *testing.T) {
	cases := map[string]string{
		"v0.2.0":        "v0.2.0",
		"v0.2.0-rc.1":   "v0.2.0-rc.1",
		"edge-abc123":   "develop",
		"dev":           "develop",
		"":              "develop",
		"v0.2.0-rc.1+x": "develop",
	}
	for version, want := range cases {
		if got := docRef(version); got != want {
			t.Errorf("docRef(%q) = %q, want %q", version, got, want)
		}
	}
}
