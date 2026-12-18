package control

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// fakeProxy records every applied set of domains.
type fakeProxy struct{ applied []string }

func (f *fakeProxy) Name() string { return "fake" }
func (f *fakeProxy) Apply(_ context.Context, routes []proxy.Route) error {
	var all []string
	for _, r := range routes {
		if r.Site != proxy.PreviewSite {
			all = append(all, r.Domains...)
		}
	}
	f.applied = append(f.applied, strings.Join(all, " "))
	return nil
}
func (f *fakeProxy) Inspect(context.Context, proxy.Route) (bool, error) { return true, nil }

func TestDomainCheckAndCertificateRetry(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.NotFoundHandler()) // certificate for example.com only
	defer tlsSrv.Close()
	ours := netip.MustParseAddr("203.0.113.10")
	e := newEnvWith(t, func(c *config.Config) { c.PublicIPs = ours.String() })
	e.s.checker.ProbeAddr = tlsSrv.Listener.Addr().String()
	e.s.checker.RootCAs = x509.NewCertPool()
	e.s.checker.RootCAs.AddCert(tlsSrv.Certificate())
	e.s.checker.LookupIP = func(_ context.Context, h string) ([]netip.Addr, error) {
		if h == "nodns.example.net" {
			return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
		}
		return []netip.Addr{ours}, nil
	}
	fake := &fakeProxy{}
	e.s.provider = fake
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "D", "example.com")
	patch := e.do(req{method: "PATCH", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin,
		body: `{"domains":[{"name":"example.com","primary":true,"redirect":false},{"name":"new.example.net","primary":false,"redirect":true},{"name":"nodns.example.net","primary":false,"redirect":true}]}`})
	if patch.Code != 200 {
		t.Fatalf("domains: %s", patch.Body.String())
	}
	post := func(path string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: "/api/sites/" + id + "/domains/" + path, cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
	}
	rec := post("check")
	for _, want := range []string{`"dns_state":"ok"`, `"dns_state":"nxdomain"`, `"tls_state":"ready"`, `"tls_state":"pending"`, `"tls_expires_at":`, `"tls_issuer":"Acme Co"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("check lacks %s: %s", want, rec.Body.String())
		}
	}

	if rec := post("example.com/certificate"); errCode(t, rec) != "domain.certificate_valid" {
		t.Errorf("valid certificate restarted: %s", rec.Body.String())
	}
	if rec := post("nodns.example.net/certificate"); errCode(t, rec) != "domain.dns_first" {
		t.Errorf("no DNS: %s", rec.Body.String())
	}
	if rec := post("other.example.org/certificate"); rec.Code != 404 {
		t.Errorf("foreign domain: %d", rec.Code)
	}
	fake.applied = nil
	if rec := post("new.example.net/certificate"); rec.Code != 200 {
		t.Fatalf("retry: %s", rec.Body.String())
	}
	// Only that domain leaves the proxy, and it comes back.
	if len(fake.applied) != 2 || strings.Contains(fake.applied[0], "new.example.net") || !strings.Contains(fake.applied[0], "example.com") ||
		!strings.Contains(fake.applied[1], "new.example.net") {
		t.Fatalf("applied: %q", fake.applied)
	}
	if rec := post("new.example.net/certificate"); errCode(t, rec) != "domain.certificate_wait" {
		t.Errorf("second retry: %s", rec.Body.String())
	}

	// Changing the primary domain keeps what is known about the domains that stay.
	patch = e.do(req{method: "PATCH", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin,
		body: `{"domains":[{"name":"example.com","primary":false,"redirect":true},{"name":"new.example.net","primary":true,"redirect":false}]}`})
	if patch.Code != 200 || !strings.Contains(patch.Body.String(), `"tls_state":"ready"`) {
		t.Fatalf("primary change: %s", patch.Body.String())
	}
}
