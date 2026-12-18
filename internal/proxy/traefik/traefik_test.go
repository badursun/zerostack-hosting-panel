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
