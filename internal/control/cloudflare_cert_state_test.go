package control

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/tlstest"
)

func tlsHandlerServer(t *testing.T, cert tls.Certificate, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func TestOnboardingProxiedCloudflareChecks(t *testing.T) {
	t.Parallel()
	edgeCert, edgeCA := tlstest.ServerCertificate(t, "panel.example.com", "zerostack.example.com.tr")
	edge := tlsHandlerServer(t, edgeCert, http.NotFoundHandler())
	originCert, originCA := tlstest.ServerCertificate(t, "other.example")
	originSrv := tlsHandlerServer(t, originCert, http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(edgeCA)
	roots.AddCert(originCA)

	e := newEnvWith(t, func(c *config.Config) {
		c.PublicIPs = "203.0.113.10"
		c.PreviewHost = "p.zerostack.example.com.tr"
	})
	e.s.checker.LookupIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "panel.example.com" || host == "p.zerostack.example.com.tr" {
			return []netip.Addr{netip.MustParseAddr("104.16.1.1")}, nil // scan-private:allow (Cloudflare published ranges)
		}
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	e.s.checker.EdgeAddr = edge.Listener.Addr().String()
	e.s.checker.ProbeAddr = originSrv.Listener.Addr().String()
	e.s.checker.RootCAs = roots
	e.s.checker.ZoneFor = func(_ context.Context, host string) string {
		if strings.HasSuffix(host, ".example.com.tr") {
			return "example.com.tr"
		}
		return "example.com"
	}
	cookie, _ := e.login()
	rec := e.do(req{method: "GET", path: "/api/onboarding/checks", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("checks: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Checks []serverCheck `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	byID := map[string]serverCheck{}
	for _, c := range body.Checks {
		byID[c.ID] = c
	}
	panel := byID["panel"]
	if panel.Status != "ok" || panel.State != "cloudflare_ready" || panel.Note != "cloudflare_origin" {
		t.Fatalf("panel check: %+v", panel)
	}

	// The preview host is two levels below its zone and the edge certificate does not cover it.
	e.s.cfg.PanelHost = "zerostack.example.com.tr"
	preview := e.s.checkHost(context.Background(), "preview", "p.zerostack.example.com.tr")
	if preview.Status != "bad" || preview.State != "cloudflare_hostname" || preview.Note != "cloudflare_two_level_preview" ||
		preview.Params["zone"] != "example.com.tr" || preview.Params["suggested"] != "zerostack-preview.example.com.tr" {
		t.Fatalf("preview check: %+v", preview)
	}

	// A Cloudflare edge that refuses the handshake is a clear error with the reason.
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
	e.s.checker.EdgeAddr = ln.Addr().String()
	refused := e.s.checkHost(context.Background(), "panel", "panel.example.com")
	if refused.Status != "bad" || refused.State != "cloudflare_handshake" {
		t.Fatalf("refused edge: %+v", refused)
	}
}

func TestDomainCheckStoresCloudflareEdgeState(t *testing.T) {
	t.Parallel()
	edgeCert, edgeCA := tlstest.ServerCertificate(t, "cf.example.com")
	edge := tlsHandlerServer(t, edgeCert, http.NotFoundHandler())
	originCert, originCA := tlstest.ServerCertificate(t, "other.example")
	originSrv := tlsHandlerServer(t, originCert, http.NotFoundHandler())
	roots := x509.NewCertPool()
	roots.AddCert(edgeCA)
	roots.AddCert(originCA)

	e := newEnvWith(t, func(c *config.Config) { c.PublicIPs = "203.0.113.10" })
	e.s.checker.LookupIP = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("104.16.1.1")}, nil // scan-private:allow (Cloudflare published ranges)
	}
	e.s.checker.EdgeAddr = edge.Listener.Addr().String()
	e.s.checker.ProbeAddr = originSrv.Listener.Addr().String()
	e.s.checker.RootCAs = roots
	e.s.checker.ZoneFor = func(context.Context, string) string { return "example.com" }
	e.s.provider = &fakeProxy{}
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "CF site", "cf.example.com")
	post := func(path string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: "/api/sites/" + id + "/domains/" + path, cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
	}
	rec := post("check")
	for _, want := range []string{`"dns_state":"proxied"`, `"tls_state":"ready"`, `"tls_edge_state":"ready"`, `"tls_origin_state":"mismatch"`, `"tls_edge_zone":"example.com"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("domain check lacks %s: %s", want, rec.Body.String())
		}
	}

	// An edge handshake failure is stored as an edge error and cannot be fixed by a certificate retry.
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
	e.s.checker.EdgeAddr = ln.Addr().String()
	rec = post("check")
	for _, want := range []string{`"dns_state":"proxied"`, `"tls_state":"error"`, `"tls_edge_state":"error"`, `"tls_edge_error":"handshake"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("edge error check lacks %s: %s", want, rec.Body.String())
		}
	}
	if rec := post("cf.example.com/certificate"); errCode(t, rec) != "domain.cloudflare_edge" {
		t.Fatalf("certificate retry on edge error: %s", rec.Body.String())
	}
}
