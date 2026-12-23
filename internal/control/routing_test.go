package control

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

func TestReconcileWithTraefikFiles(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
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
	routeFile := filepath.Join(dir, "zerostack-"+id+".yml")
	if _, err := os.Stat(routeFile); err != nil {
		t.Fatalf("route file missing: %v", err)
	}
	// Forms are off by default: no /_zerostack/ path router on the site route.
	if raw, _ := os.ReadFile(routeFile); strings.Contains(string(raw), "zerostack-forms-"+id) {
		t.Fatalf("forms router written while forms are off: %s", raw)
	}
	// Turning forms on adds the path router; an old installation without
	// ZEROSTACK_FORMS_UPSTREAM derives the upstream (zerostack-origin:8081 -> zerostack-control:8082).
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"enabled":true}`, "version", e.formsVersion(t, cookie, id))}); rec.Code != 200 {
		t.Fatalf("enable forms: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(routeFile); !strings.Contains(string(raw), "zerostack-forms-"+id) || !strings.Contains(string(raw), "PathPrefix(`/_zerostack/`)") {
		t.Fatalf("forms router missing from derived route: %s", raw)
	}
	serviceFile := filepath.Join(dir, "zerostack-origin.yml")
	if raw, _ := os.ReadFile(serviceFile); !strings.Contains(string(raw), "zerostack-control:8082") {
		t.Fatalf("forms service missing from derived service file: %s", raw)
	}
	// Turning forms off again removes the path router and service; no path residue.
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"enabled":false}`, "version", e.formsVersion(t, cookie, id))}); rec.Code != 200 {
		t.Fatalf("disable forms: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(routeFile); strings.Contains(string(raw), "zerostack-forms-"+id) {
		t.Fatalf("forms router left after disabling forms: %s", raw)
	}
	if raw, _ := os.ReadFile(serviceFile); strings.Contains(string(raw), "zerostack-forms") {
		t.Fatalf("forms service left after disabling forms: %s", raw)
	}
	// Turn it back on so suspension/deletion also cleans up a route that carries the path.
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"enabled":true}`, "version", e.formsVersion(t, cookie, id))}); rec.Code != 200 {
		t.Fatalf("re-enable forms: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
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
	t.Parallel()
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

// answerDNS is a minimal UDP responder for one A record and empty AAAA answers.
func answerDNS(conn net.PacketConn) {
	buf := make([]byte, 512)
	for {
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		q := buf[:n]
		if n < 17 || binary.BigEndian.Uint16(q[4:6]) != 1 {
			continue
		}
		i := 12
		for i < n && q[i] != 0 {
			i += int(q[i]) + 1
		}
		if i+3 > n {
			continue
		}
		qtype := binary.BigEndian.Uint16(q[i+1 : i+3])
		question := q[12 : i+5]
		resp := append([]byte{}, q[0], q[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0)
		resp = append(resp, question...)
		if qtype == 1 {
			resp[7] = 1
			resp = append(resp, 0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 192, 0, 2, 10)
		}
		_, _ = conn.WriteTo(resp, addr)
	}
}

func TestCheckerUsesConfiguredDNSServer(t *testing.T) {
	t.Parallel()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go answerDNS(conn)
	c, err := newChecker(&config.Config{PublicIPs: "192.0.2.10", DNSServer: conn.LocalAddr().String()}, "tok")
	if err != nil {
		t.Fatal(err)
	}
	ips, err := c.LookupIP(context.Background(), "site.test")
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != 1 || ips[0].String() != "192.0.2.10" {
		t.Fatalf("ips = %v", ips)
	}
}

func TestReconcileAppliesRoutesWithoutWaitingForDNS(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, nil)
	fp := &fakeProxy{}
	e.s.provider = fp
	lookups := 0
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		lookups++
		return nil, errors.New("DNS lookup must not run while applying routes")
	}
	cookie, csrf := e.login()
	e.createSite(cookie, csrf, "Split", "split.example.com")
	if err := e.s.reconcile(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if len(fp.applied) == 0 || !strings.Contains(fp.applied[0], "split.example.com") {
		t.Fatalf("routes were not applied: %q", fp.applied)
	}
	if lookups != 0 {
		t.Fatalf("reconcile ran %d DNS lookup(s) synchronously", lookups)
	}
	var queued int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobDomainObserve).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("observe job queued = %d, err=%v", queued, err)
	}
}

func TestReconcileFollowUpWhileRunningAppliesNewSite(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, nil)
	fp := &fakeProxy{}
	e.s.provider = fp
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	cookie, csrf := e.login()
	e.createSite(cookie, csrf, "A", "a.example.com")
	triggered := false
	fp.onApply = func() error {
		if triggered {
			return nil
		}
		triggered = true
		e.createSite(cookie, csrf, "B", "b.example.com")
		e.s.requestReconcile()
		e.s.requestReconcile()
		return nil
	}
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fp.applied) != 2 || !strings.Contains(fp.applied[1], "b.example.com") {
		t.Fatalf("applied routes = %q, want one follow-up round with site B", fp.applied)
	}
}

func TestObserveFollowUpWhileRunningSeesNewDomain(t *testing.T) {
	t.Parallel()
	e := newEnvWith(t, nil)
	fp := &fakeProxy{}
	e.s.provider = fp
	var lookups []string
	triggered := false
	cookie, csrf := e.login()
	e.s.checker.LookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		lookups = append(lookups, host)
		if host == "a.example.com" && !triggered {
			triggered = true
			e.createSite(cookie, csrf, "B", "b.example.com")
			e.s.requestObserve(nil)
		}
		return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
	}
	e.createSite(cookie, csrf, "A", "a.example.com")
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	seenB := false
	for _, h := range lookups {
		if h == "b.example.com" {
			seenB = true
		}
	}
	var observedB int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM site_domains WHERE domain = 'b.example.com' AND checked_at IS NOT NULL AND dns_state = 'nxdomain'`).Scan(&observedB); err != nil {
		t.Fatal(err)
	}
	if !seenB || observedB != 1 {
		t.Fatalf("lookups=%v observedB=%d; want follow-up observation of b.example.com", lookups, observedB)
	}
}
