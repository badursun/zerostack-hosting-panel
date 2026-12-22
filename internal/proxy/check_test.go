package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/tlstest"
)

func startTLSServer(t *testing.T, cert tls.Certificate, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestChecker(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(manifest.ProbeHeader) == "tok" && (r.Host == "example.com" || r.Host == "cf.example") {
			w.Header().Set(manifest.SiteHeader, "s_a")
		}
	})
	originCert, originCA := tlstest.ServerCertificate(t, "example.com")
	srv := startTLSServer(t, originCert, handler)
	edgeCert, edgeCA := tlstest.ServerCertificate(t, "example.com", "cf.example")
	edge := startTLSServer(t, edgeCert, handler)
	roots := x509.NewCertPool()
	roots.AddCert(originCA)
	roots.AddCert(edgeCA)
	ours := netip.MustParseAddr("203.0.113.10")
	c := NewChecker([]netip.Addr{ours}, srv.Listener.Addr().String(), roots, "tok")
	c.EdgeAddr = edge.Listener.Addr().String()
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
		{"cf.example", DNSProxied, TLSReady, true}, // visitor sees a valid Cloudflare edge certificate
	}
	for _, tc := range cases {
		st := c.Check(context.Background(), tc.domain, "s_a")
		if st.DNS != tc.dns || st.TLS != tc.tls || st.Routed != tc.routed {
			t.Errorf("%s: %+v, want dns=%s tls=%s routed=%v", tc.domain, st, tc.dns, tc.tls, tc.routed)
		}
	}
	cf := c.Check(context.Background(), "cf.example", "s_a")
	if cf.Edge != EdgeStateReady || cf.Origin != OriginStateMismatch || cf.EdgeZone != "cf.example" || cf.EdgeDeep {
		t.Errorf("proxied edge/origin state: %+v", cf)
	}
	if cf.Expires.IsZero() || cf.Issuer != "ZeroStack test CA" {
		t.Errorf("edge certificate facts: %+v", cf)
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

func TestProxiedOriginReadyAndMismatch(t *testing.T) {
	originCert, originCA := tlstest.ServerCertificate(t, "www.example.com")
	origin := startTLSServer(t, originCert, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(manifest.ProbeHeader) == "tok" && r.Host == "www.example.com" {
			w.Header().Set(manifest.SiteHeader, "s_a")
		}
	}))
	edgeCert, edgeCA := tlstest.ServerCertificate(t, "www.example.com")
	edge := startTLSServer(t, edgeCert, http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(originCA)
	roots.AddCert(edgeCA)
	c := NewChecker(nil, origin.Listener.Addr().String(), roots, "tok")
	c.EdgeAddr = edge.Listener.Addr().String()
	c.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("104.16.1.1")}, nil // scan-private:allow (Cloudflare published ranges)
	}
	st := c.Check(context.Background(), "www.example.com", "s_a")
	if st.DNS != DNSProxied || st.Edge != EdgeStateReady || st.Origin != OriginStateReady || st.TLS != TLSReady || !st.Routed || st.EdgeZone != "example.com" {
		t.Fatalf("proxied ready: %+v", st)
	}

	// An origin certificate for another name works for Cloudflare Full, but not Full (strict).
	mismatchCert, mismatchCA := tlstest.ServerCertificate(t, "other.example")
	other := startTLSServer(t, mismatchCert, origin.Config.Handler)
	roots.AddCert(mismatchCA)
	c.ProbeAddr = other.Listener.Addr().String()
	st = c.Check(context.Background(), "www.example.com", "s_a")
	if st.Edge != EdgeStateReady || st.Origin != OriginStateMismatch || st.TLS != TLSReady {
		t.Fatalf("origin mismatch: %+v", st)
	}
}

func TestProxiedEdgeFailureReasons(t *testing.T) {
	validCert, validCA := tlstest.ServerCertificate(t, "example.com")
	edge := startTLSServer(t, validCert, http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(validCA)
	c := NewChecker(nil, "", roots, "tok")
	c.EdgeAddr = edge.Listener.Addr().String()
	c.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("104.16.1.1")}, nil // scan-private:allow (Cloudflare published ranges)
	}

	// The edge certificate is for another name.
	st := c.Check(context.Background(), "www.example.com", "s_a")
	if st.Edge != EdgeStateError || st.EdgeReason != EdgeReasonHostname || st.TLS != TLSError || st.EdgeDeep {
		t.Fatalf("hostname mismatch: %+v", st)
	}

	// Two levels below the zone: same mismatch, and the rule is visible.
	st = c.Check(context.Background(), "p.zerostack.example.com.tr", "s_a")
	if st.Edge != EdgeStateError || st.EdgeReason != EdgeReasonHostname || !st.EdgeDeep || st.EdgeZone != "example.com.tr" {
		t.Fatalf("deep subdomain: %+v", st)
	}

	// A different, untrusted certificate is a certificate problem.
	untrustedCert, _ := tlstest.ServerCertificate(t, "example.com")
	untrusted := startTLSServer(t, untrustedCert, http.NotFoundHandler())
	c.EdgeAddr = untrusted.Listener.Addr().String()
	st = c.Check(context.Background(), "example.com", "s_a")
	if st.Edge != EdgeStateError || st.EdgeReason != EdgeReasonCertificate || st.TLS != TLSError {
		t.Fatalf("untrusted certificate: %+v", st)
	}

	// A listener that closes the connection refuses the handshake.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	c.EdgeAddr = ln.Addr().String()
	st = c.Check(context.Background(), "example.com", "s_a")
	if st.Edge != EdgeStateError || st.EdgeReason != EdgeReasonHandshake || st.TLS != TLSError {
		t.Fatalf("refused handshake: %+v", st)
	}

	// Nothing listens on the edge address.
	c.EdgeAddr = "127.0.0.1:1"
	st = c.Check(context.Background(), "example.com", "s_a")
	if st.Edge != EdgeStateError || st.EdgeReason != EdgeReasonUnreachable || st.TLS != TLSError {
		t.Fatalf("unreachable: %+v", st)
	}

	// The zone callback is used when set (for example from Cloudflare's API).
	c.ZoneFor = func(context.Context, string) string { return "example.com.tr" }
	c.EdgeAddr = edge.Listener.Addr().String()
	st = c.Check(context.Background(), "p.zerostack.example.com.tr", "s_a")
	if st.EdgeZone != "example.com.tr" || !st.EdgeDeep {
		t.Fatalf("resolved zone: %+v", st)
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
