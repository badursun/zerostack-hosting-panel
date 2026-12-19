package traefik

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/proxytest"
)

func TestApplyOwnsOnlyItsFiles(t *testing.T) {
	dir := t.TempDir()
	third := filepath.Join(dir, "other-app.yml")
	os.WriteFile(third, []byte("http:\n  routers:\n    other: {rule: \"Host(`app.example.org`)\", service: other}\n"), 0o644)
	stale := filepath.Join(dir, "zerostack-s_gone.yml")
	os.WriteFile(stale, []byte("{}"), 0o644)
	p, err := New(dir, []string{"websecure"}, "le", "http://zerostack-origin:8081", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	routes := []proxy.Route{{Site: "s_a", Domains: []string{"a.example.com", "www.a.example.com"}}}
	if err := p.Apply(ctx, routes); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("stale ZeroStack file not removed")
	}
	if b, _ := os.ReadFile(third); !strings.Contains(string(b), "app.example.org") {
		t.Fatal("third-party file changed")
	}
	var cfg struct {
		HTTP struct {
			Routers map[string]struct {
				Rule        string
				EntryPoints []string
				Service     string
				TLS         map[string]string
			}
		}
	}
	b, _ := os.ReadFile(filepath.Join(dir, "zerostack-s_a.yml"))
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	r := cfg.HTTP.Routers["zerostack-site-s_a"]
	if r.Rule != "Host(`a.example.com`) || Host(`www.a.example.com`)" || r.Service != "zerostack-origin" || r.TLS["certResolver"] != "le" {
		t.Fatalf("router: %+v", r)
	}
	if ok, err := p.Inspect(ctx, routes[0]); !ok || err != nil {
		t.Fatalf("inspect: %v %v", ok, err)
	}
	// Unchanged config is not rewritten (Traefik would reload for nothing).
	old := time.Now().Add(-time.Hour)
	os.Chtimes(filepath.Join(dir, "zerostack-s_a.yml"), old, old)
	p.Apply(ctx, routes)
	if st, _ := os.Stat(filepath.Join(dir, "zerostack-s_a.yml")); st.ModTime().After(old.Add(time.Minute)) {
		t.Fatal("unchanged file rewritten")
	}
	// Removing the site removes its file only.
	p.Apply(ctx, nil)
	if _, err := os.Stat(filepath.Join(dir, "zerostack-s_a.yml")); !os.IsNotExist(err) {
		t.Fatal("route of removed site kept")
	}
	if _, err := os.Stat(third); err != nil {
		t.Fatal("third-party file removed")
	}
}

func TestInjectionRefused(t *testing.T) {
	p, _ := New(t.TempDir(), []string{"websecure"}, "", "http://origin:8081", "")
	for _, d := range []string{"a.com`) || PathPrefix(`/", "a.com\n", "A.COM", "a com"} {
		if err := p.Apply(context.Background(), []proxy.Route{{Site: "s_a", Domains: []string{d}}}); err == nil {
			t.Errorf("domain %q accepted", d)
		}
	}
	if _, err := New(t.TempDir(), []string{"web`secure"}, "", "http://o:1", ""); err == nil {
		t.Error("bad entry point accepted")
	}
	if _, err := New(t.TempDir(), []string{"websecure"}, "le\"x", "http://o:1", ""); err == nil {
		t.Error("bad resolver accepted")
	}
}

func TestCertificateFile(t *testing.T) {
	dir := t.TempDir()
	p, err := New(dir, []string{"websecure"}, "le", "http://zerostack-origin:8081", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cert := proxytest.Certificate(t, "a.example.com")
	route := proxy.Route{Site: "s_a", Domains: []string{"a.example.com"}, Cert: &cert}
	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "zerostack-cert-s_a.yml")
	st, err := os.Stat(file)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("certificate file: %v %v", st, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "zerostack-s_a.yml")); strings.Contains(string(b), "PRIVATE KEY") {
		t.Fatal("key in the world-readable router file")
	}
	// A broken pair is refused before anything is written, without quoting the key.
	bad := route
	bad.Cert = &proxy.Certificate{Chain: cert.Chain, Key: "-----BEGIN PRIVATE KEY-----\ncanary\n-----END PRIVATE KEY-----"}
	if err := p.Apply(ctx, []proxy.Route{bad}); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("broken pair: %v", err)
	}
	route.Cert = nil
	if err := p.Apply(ctx, []proxy.Route{route}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("certificate file kept")
	}
}

func TestFormsRouterAndCleanup(t *testing.T) {
	dir := t.TempDir()
	p, err := New(dir, []string{"websecure"}, "le", "http://zerostack-origin:8081", "")
	if err != nil {
		t.Fatal(err)
	}
	p.FormsUpstream = "http://zerostack-control:8082"
	ctx := context.Background()
	alpha := proxy.Route{Site: "s_a", Domains: []string{"a.example.com", "www.a.example.com"}}
	preview := proxy.Route{Site: proxy.PreviewSite, Domains: []string{"p.example.com"}}
	if err := p.Apply(ctx, []proxy.Route{alpha, preview}); err != nil {
		t.Fatal(err)
	}
	read := func(path string) map[string]any {
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	cfg := read("zerostack-s_a.yml")
	routers := cfg["http"].(map[string]any)["routers"].(map[string]any)
	formsRouter, ok := routers["zerostack-forms-s_a"].(map[string]any)
	if !ok {
		t.Fatalf("no forms router: %v", routers)
	}
	wantRule := "(Host(`a.example.com`) || Host(`www.a.example.com`)) && PathPrefix(`/_zerostack/`)"
	if formsRouter["rule"] != wantRule || formsRouter["service"] != "zerostack-forms" || formsRouter["priority"].(float64) != 100 {
		t.Fatalf("forms router: %+v", formsRouter)
	}
	svc := read("zerostack-origin.yml")["http"].(map[string]any)["services"].(map[string]any)
	servers := svc["zerostack-forms"].(map[string]any)["loadBalancer"].(map[string]any)["servers"].([]any)
	if servers[0].(map[string]any)["url"] != "http://zerostack-control:8082" {
		t.Fatalf("forms service: %v", svc)
	}
	previewCfg := read("zerostack-s_preview.yml")
	previewRouters := previewCfg["http"].(map[string]any)["routers"].(map[string]any)
	if _, exists := previewRouters["zerostack-forms-s_preview"]; exists {
		t.Fatal("preview got a forms router")
	}
	if ok, err := p.Inspect(ctx, alpha); !ok || err != nil {
		t.Fatalf("inspect forms: %v %v", ok, err)
	}
	// Turning forms off removes the forms router and service, and Inspect notices the change.
	p.FormsUpstream = ""
	if ok, _ := p.Inspect(ctx, alpha); ok {
		t.Fatal("old forms file still matches after forms disabled")
	}
	if err := p.Apply(ctx, []proxy.Route{alpha, preview}); err != nil {
		t.Fatal(err)
	}
	routers = read("zerostack-s_a.yml")["http"].(map[string]any)["routers"].(map[string]any)
	if _, exists := routers["zerostack-forms-s_a"]; exists {
		t.Fatal("forms router left after disable")
	}
	svc = read("zerostack-origin.yml")["http"].(map[string]any)["services"].(map[string]any)
	if _, exists := svc["zerostack-forms"]; exists {
		t.Fatal("forms service left after disable")
	}
	// A site with forms off has no forms router, and when no site uses forms the forms
	// service is gone too.
	p.FormsUpstream = "http://zerostack-control:8082"
	offRoute := proxy.Route{Site: "s_a", Domains: []string{"a.example.com", "www.a.example.com"}, NoForms: true}
	if err := p.Apply(ctx, []proxy.Route{offRoute, preview}); err != nil {
		t.Fatal(err)
	}
	routers = read("zerostack-s_a.yml")["http"].(map[string]any)["routers"].(map[string]any)
	if _, exists := routers["zerostack-forms-s_a"]; exists {
		t.Fatal("forms router written for a forms-off site")
	}
	svc = read("zerostack-origin.yml")["http"].(map[string]any)["services"].(map[string]any)
	if _, exists := svc["zerostack-forms"]; exists {
		t.Fatal("forms service kept when no site uses forms")
	}
	p.FormsUpstream = "not a url"
	if err := p.Apply(ctx, nil); err == nil {
		t.Fatal("invalid forms upstream accepted")
	}
}
