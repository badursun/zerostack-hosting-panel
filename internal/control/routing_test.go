package control

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

func TestReconcileWithTraefikFiles(t *testing.T) {
	dir := t.TempDir()
	e := newEnvWith(t, func(c *config.Config) {
		c.Proxy, c.TraefikDir, c.TraefikEntryPoints, c.OriginUpstream = "traefik", dir, "websecure", "http://zerostack-origin:8081"
	})
	cookie, csrf := e.login()
	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "A", "domain": "a.example.com", "expires_on": "2030-01-01"},
		zipBytes(t, map[string]string{"index.html": "x"}))
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	ctx := context.Background()
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var id, state, tls, dns string
	e.s.db.R.QueryRow(`SELECT site_id, proxy_state, tls_state, dns_state FROM site_domains WHERE domain = 'a.example.com'`).Scan(&id, &state, &tls, &dns)
	if _, err := os.Stat(filepath.Join(dir, "zerostack-"+id+".yml")); err != nil {
		t.Fatalf("route file missing: %v", err)
	}
	if state != "applied" || tls != "not_checked" {
		t.Fatalf("states: proxy=%s tls=%s dns=%s", state, tls, dns)
	}

	// Suspend keeps the route (origin answers 503); delete removes it.
	e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`})
	e.s.jobs.RunOnce(ctx)
	if _, err := os.Stat(filepath.Join(dir, "zerostack-"+id+".yml")); err != nil {
		t.Fatal("suspended site lost its route")
	}
	e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"A"}`})
	e.s.jobs.RunOnce(ctx)
	if _, err := os.Stat(filepath.Join(dir, "zerostack-"+id+".yml")); !os.IsNotExist(err) {
		t.Fatal("deleted site kept its route")
	}
}

func TestReconcileProviderDownKeepsContent(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) {
		c.Proxy, c.CaddyAdmin, c.CaddyServer, c.OriginUpstream = "caddy", "http://127.0.0.1:1", "srv0", "http://zerostack-origin:8081"
	})
	cookie, csrf := e.login()
	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "A", "domain": "a.example.com", "expires_on": "2030-01-01"},
		zipBytes(t, map[string]string{"index.html": "x"}))
	if rec.Code != 201 {
		t.Fatalf("site creation must not depend on the proxy: %d", rec.Code)
	}
	e.s.jobs.RunOnce(context.Background())
	var state, lastErr string
	e.s.db.R.QueryRow(`SELECT proxy_state, last_error FROM site_domains WHERE domain = 'a.example.com'`).Scan(&state, &lastErr)
	if state != "error" || lastErr == "" {
		t.Fatalf("proxy failure not reported: %s %q", state, lastErr)
	}
}
