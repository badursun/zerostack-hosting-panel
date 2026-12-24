package control

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

func TestOnboardingChecks(t *testing.T) {
	t.Parallel()
	site := httptest.NewServer(http.NotFoundHandler()) // the site server knows no such host, but answers
	defer site.Close()
	e := newEnvWith(t, func(c *config.Config) { c.PublicIPs = "192.0.2.10"; c.OriginUpstream = site.URL })
	cookie, _ := e.login()
	dns := map[string][]netip.Addr{}
	e.s.checker.LookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		if list, ok := dns[host]; ok {
			return list, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	states := func() map[string]string {
		t.Helper()
		rec := e.do(req{method: "GET", path: "/api/onboarding/checks", cookie: cookie})
		var body struct{ Checks []serverCheck }
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
			t.Fatalf("%d %s", rec.Code, rec.Body.String())
		}
		out := map[string]string{}
		for _, c := range body.Checks {
			out[c.ID] = c.Status + " " + c.State
		}
		return out
	}
	expect := func(when string, want map[string]string) {
		t.Helper()
		got := states()
		for id, w := range want {
			if got[id] != w {
				t.Errorf("%s: %s is %q, want %q", when, id, got[id], w)
			}
		}
	}
	e.s.updateFreeDisk = func(string) (int64, error) { return 5 << 30, nil }
	expect("new", map[string]string{"storage": "ok ok", "origin": "ok ok", "proxy": "warn none", "address": "ok ok", "panel": "warn no_dns"})
	dns[e.s.cfg.PanelHost] = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	expect("DNS set", map[string]string{"panel": "ok ok"})
	dns[e.s.cfg.PanelHost] = []netip.Addr{netip.MustParseAddr("198.51.100.7")}
	e.s.updateFreeDisk = func(string) (int64, error) { return 100 << 20, nil }
	e.s.checker.PublicIPs = nil
	site.Close()
	expect("broken", map[string]string{"storage": "bad full", "origin": "bad unreachable", "address": "warn missing"})
	if left, _ := filepath.Glob(filepath.Join(e.s.cfg.DataDir, "*", ".check-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if os.Geteuid() != 0 {
		dir := filepath.Join(e.s.cfg.DataDir, "content")
		if err := os.Chmod(dir, 0o555); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(dir, 0o755)
		expect("read-only", map[string]string{"storage": "bad not_writable"})
	}
}
