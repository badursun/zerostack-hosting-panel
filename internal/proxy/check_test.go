package proxy

import (
	"context"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

func TestChecker(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(manifest.ProbeHeader) == "tok" && r.Host == "example.com" {
			w.Header().Set(manifest.SiteHeader, "s_a")
		}
	}))
	defer srv.Close()
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	ours := netip.MustParseAddr("203.0.113.10")
	c := NewChecker([]netip.Addr{ours}, srv.Listener.Addr().String(), roots, "tok")
	dns := map[string][]netip.Addr{
		"example.com":       {ours},
		"other.example.net": {ours},
		"elsewhere.example": {netip.MustParseAddr("198.51.100.1")},
		"cf.example":        {netip.MustParseAddr("104.16.1.1")}, // scan-private:allow (Cloudflare published ranges)
	}
	c.LookupIP = func(_ context.Context, h string) ([]netip.Addr, error) {
		if a, ok := dns[h]; ok {
			return a, nil
		}
		return nil, &net.DNSError{Err: "no such host", Name: h, IsNotFound: true}
	}
	cases := []struct {
		domain, dns, tls string
		routed           bool
	}{
		{"example.com", DNSOK, TLSReady, true},          // cert covers example.com
		{"other.example.net", DNSOK, TLSPending, false}, // no certificate for this name yet
		{"elsewhere.example", DNSMismatch, TLSNotChecked, false},
		{"missing.example", DNSMissing, TLSNotChecked, false},
		{"cf.example", DNSProxied, TLSPending, false},
	}
	for _, tc := range cases {
		st := c.Check(context.Background(), tc.domain, "s_a")
		if st.DNS != tc.dns || st.TLS != tc.tls || st.Routed != tc.routed {
			t.Errorf("%s: %+v, want dns=%s tls=%s routed=%v", tc.domain, st, tc.dns, tc.tls, tc.routed)
		}
	}
	// Without the token origin does not reveal the site.
	c.ProbeToken = "wrong"
	if st := c.Check(context.Background(), "example.com", "s_a"); st.Routed {
		t.Error("routed without token")
	}
	// No public IPs configured: DNS unknown, TLS still checked.
	c.PublicIPs, c.ProbeToken = nil, "tok"
	if st := c.Check(context.Background(), "example.com", "s_a"); st.DNS != DNSUnknown || st.TLS != TLSReady {
		t.Errorf("unknown dns: %+v", st)
	}
}

func TestRouteValidateAndSiteOf(t *testing.T) {
	if (Route{Site: "s_a", Domains: []string{"a.example.com"}}).Validate() != nil {
		t.Fatal("valid route rejected")
	}
	if (Route{Site: "../x", Domains: []string{"a.example.com"}}).Validate() == nil || (Route{Site: "s_a"}).Validate() == nil {
		t.Fatal("invalid route accepted")
	}
	if SiteOf("zerostack-site-s_abc") != "s_abc" || SiteOf("other-route") != "" || SiteOf("zerostack-site-x;y") != "" {
		t.Fatal("SiteOf")
	}
}
