package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"
)

// checkProxied observes a domain whose DNS points at Cloudflare's proxy: what a visitor's TLS
// connection reaches at Cloudflare's edge, and what certificate the origin behind Cloudflare
// presents. The visitor-facing certificate is the edge one; the origin's certificate only
// decides whether Cloudflare's Full (strict) mode can work.
func (c *Checker) checkProxied(ctx context.Context, domain, site string, addrs []netip.Addr, own *x509.Certificate, st DomainState) DomainState {
	st.EdgeZone = Zone(domain)
	if c.ZoneFor != nil {
		if z := c.ZoneFor(ctx, domain); z != "" {
			st.EdgeZone = z
		}
	}
	st.EdgeDeep = BeyondZoneOneLevel(domain, st.EdgeZone)
	st.Edge, st.EdgeReason = c.checkEdge(ctx, domain, addrs, &st)
	if st.Edge == EdgeStateError {
		st.TLS = TLSError
		st.TLSDetail = "cloudflare edge: " + st.EdgeReason
		return st
	}
	st.TLS = TLSReady
	st.TLSDetail = "cloudflare edge valid"
	if c.ProbeAddr == "" {
		return st
	}
	observation := c.observeOriginTLS(ctx, domain)
	strict := observation.state == TLSReady
	if observation.state == TLSPending && own != nil && own.VerifyHostname(domain) == nil && time.Now().Before(own.NotAfter) {
		if leaf, err := c.Served(ctx, domain); err == nil && leaf.Equal(own) {
			strict, observation.mismatch = true, false
		}
	}
	switch {
	case strict:
		st.Origin = OriginStateReady
	case observation.mismatch:
		st.Origin = OriginStateMismatch
	default:
		st.Origin = OriginStateNotReady
	}
	// The visitor-facing certificate was checked above; the probe only asks whether the
	// web server passes this domain to origin, so its certificate must not stop it.
	st.Routed = c.probe(ctx, domain, site, false)
	return st
}

// checkEdge connects to Cloudflare's edge for the domain with the system roots (or the
// configured extra roots) and verifies the certificate a visitor would see. On failure it
// returns EdgeStateError and a reason code; it never returns details that only make sense as
// raw TLS text.
func (c *Checker) checkEdge(ctx context.Context, domain string, addrs []netip.Addr, st *DomainState) (string, string) {
	targets := c.edgeTargets(addrs)
	if len(targets) == 0 {
		return EdgeStateError, EdgeReasonUnreachable
	}
	reason := ""
	for _, target := range targets {
		d := net.Dialer{}
		conn, err := d.DialContext(ctx, "tcp", target)
		if err != nil {
			continue
		}
		tc := tls.Client(conn, &tls.Config{ServerName: domain, RootCAs: c.RootCAs, MinVersion: tls.VersionTLS12})
		err = tc.HandshakeContext(ctx)
		if err != nil {
			_ = conn.Close()
			if r := edgeFailureReason(err, domain); reason == "" || reason == EdgeReasonUnreachable {
				reason = r
			}
			continue
		}
		state := tc.ConnectionState()
		_ = tc.Close()
		if len(state.PeerCertificates) == 0 {
			if reason == "" {
				reason = EdgeReasonCertificate
			}
			continue
		}
		cert := state.PeerCertificates[0]
		st.Expires, st.Issuer = cert.NotAfter, issuerName(cert)
		return EdgeStateReady, ""
	}
	if reason == "" {
		reason = EdgeReasonUnreachable
	}
	return EdgeStateError, reason
}

func (c *Checker) edgeTargets(addrs []netip.Addr) []string {
	if c.EdgeAddr != "" {
		return []string{c.EdgeAddr}
	}
	var out []string
	for _, a := range addrs {
		a = a.Unmap()
		if isCloudflare(a) {
			out = append(out, net.JoinHostPort(a.String(), "443"))
		}
	}
	return out
}

func edgeFailureReason(err error, domain string) string {
	var hostErr x509.HostnameError
	if errors.As(err, &hostErr) {
		return EdgeReasonHostname
	}
	var cve *tls.CertificateVerificationError
	if errors.As(err, &cve) {
		if errors.As(cve.Err, &hostErr) {
			return EdgeReasonHostname
		}
		if len(cve.UnverifiedCertificates) > 0 && cve.UnverifiedCertificates[0].VerifyHostname(domain) != nil {
			return EdgeReasonHostname
		}
		return EdgeReasonCertificate
	}
	var invalid x509.CertificateInvalidError
	if errors.As(err, &invalid) {
		return EdgeReasonCertificate
	}
	var unknown x509.UnknownAuthorityError
	if errors.As(err, &unknown) {
		return EdgeReasonCertificate
	}
	if strings.Contains(err.Error(), "remote error") {
		return EdgeReasonHandshake
	}
	var op *net.OpError
	if errors.As(err, &op) && op.Op == "dial" {
		return EdgeReasonUnreachable
	}
	return EdgeReasonHandshake
}
