package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// DNS states.
const (
	DNSOK       = "ok"       // every address is one of the configured public IPs
	DNSProxied  = "proxied"  // the domain resolves to Cloudflare's proxy
	DNSMismatch = "mismatch" // resolves elsewhere
	DNSMissing  = "nxdomain" // no such domain / no address records
	DNSUnknown  = "unknown"  // public IPs not configured: cannot judge
	DNSError    = "error"    // lookup failed
)

// TLS states.
const (
	TLSReady      = "ready"
	TLSPending    = "pending"     // no valid certificate yet (normal right after creation)
	TLSError      = "error"       // e.g. expired certificate, handshake impossible
	TLSNotChecked = "not_checked" // DNS does not point here: nothing to check
)

// Edge states, reasons and origin states for a domain behind Cloudflare's proxy.
const (
	EdgeStateReady = "ready"
	EdgeStateError = "error"

	EdgeReasonHandshake   = "handshake"   // Cloudflare refused the TLS handshake
	EdgeReasonHostname    = "hostname"    // Cloudflare's certificate does not cover the name
	EdgeReasonCertificate = "certificate" // Cloudflare's certificate is expired or invalid
	EdgeReasonUnreachable = "unreachable" // no Cloudflare address could be reached

	OriginStateReady    = "ready"     // a valid origin certificate matching the name
	OriginStateMismatch = "mismatch"  // the origin certificate does not cover the name
	OriginStateNotReady = "not_ready" // missing, untrusted or invalid origin certificate
)

// DomainState is the real, observed state of one domain.
type DomainState struct {
	DNS       string
	DNSDetail string
	TLS       string
	TLSDetail string
	// Expires and Issuer describe the valid certificate the proxy presented (for a proxied
	// domain, the Cloudflare edge certificate a visitor sees).
	Expires time.Time
	Issuer  string
	Routed  bool // the proxy forwards the domain to origin, which answered for this site

	// For a domain behind Cloudflare's proxy: what a visitor's TLS connection reaches at
	// Cloudflare's edge (Edge / EdgeReason / EdgeDeep / EdgeZone) and what certificate the
	// origin behind Cloudflare presents (Origin).
	Edge       string
	EdgeReason string
	EdgeDeep   bool
	EdgeZone   string
	Origin     string
}

// Checker observes DNS, TLS and routing of domains from the control plane.
type Checker struct {
	PublicIPs  []netip.Addr
	ProbeAddr  string         // host:port of the proxy's HTTPS listener as seen from control
	RootCAs    *x509.CertPool // nil: system roots
	ProbeToken string         // origin echoes the site id only for requests carrying it
	LookupIP   func(ctx context.Context, host string) ([]netip.Addr, error)
	Timeout    time.Duration
	// EdgeAddr, when set, is the host:port of a TLS listener used for the Cloudflare edge
	// check instead of the domain's Cloudflare addresses on port 443 (tests).
	EdgeAddr string
	// ZoneFor resolves the registered DNS zone of a host (Cloudflare's API when an account
	// is connected, otherwise DNS NS/SOA). When nil the static Zone helper is used.
	ZoneFor func(ctx context.Context, host string) string
}

// NewChecker builds a checker with the system resolver.
func NewChecker(publicIPs []netip.Addr, probeAddr string, roots *x509.CertPool, token string) *Checker {
	r := &net.Resolver{}
	return &Checker{PublicIPs: publicIPs, ProbeAddr: probeAddr, RootCAs: roots, ProbeToken: token, Timeout: 10 * time.Second,
		LookupIP: func(ctx context.Context, host string) ([]netip.Addr, error) { return r.LookupNetIP(ctx, "ip", host) }}
}

// ParseIPs parses a comma-separated list of addresses.
func ParseIPs(s string) ([]netip.Addr, error) {
	var out []netip.Addr
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, fmt.Errorf("public IP %q: %w", part, err)
		}
		out = append(out, a.Unmap())
	}
	return out, nil
}

// Cloudflare's published proxy ranges (https://www.cloudflare.com/ips/).
var cloudflare = func() []netip.Prefix {
	var out []netip.Prefix
	for _, s := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22", "141.101.64.0/18", // scan-private:allow (Cloudflare published ranges)
		"108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20", "197.234.240.0/22", "198.41.128.0/17", // scan-private:allow (Cloudflare published ranges)
		"162.158.0.0/15", "104.16.0.0/13", "104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22", // scan-private:allow (Cloudflare published ranges)
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32", "2405:8100::/32",
		"2a06:98c0::/29", "2c0f:f248::/32",
	} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func isCloudflare(a netip.Addr) bool {
	for _, p := range cloudflare {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// Check observes one domain of a site.
func (c *Checker) Check(ctx context.Context, domain, site string) DomainState {
	return c.CheckCert(ctx, domain, site, nil)
}

// CheckCert is Check for a site whose certificate ZeroStack installed itself: own is right for the
// domain although its issuer is not in the public root stores (Cloudflare trusts it).
func (c *Checker) CheckCert(ctx context.Context, domain, site string, own *x509.Certificate) DomainState {
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	st := DomainState{}
	addrs, err := c.LookupIP(ctx, domain)
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr) && dnsErr.IsNotFound, err == nil && len(addrs) == 0:
		st.DNS, st.DNSDetail = DNSMissing, ""
	case err != nil:
		st.DNS, st.DNSDetail = DNSError, "lookup failed"
	default:
		var strs []string
		allOurs, allCF := true, true
		for _, a := range addrs {
			a = a.Unmap()
			strs = append(strs, a.String())
			if !slices.Contains(c.PublicIPs, a) {
				allOurs = false
			}
			if !isCloudflare(a) {
				allCF = false
			}
		}
		st.DNSDetail = strings.Join(strs, ", ")
		switch {
		case allCF:
			st.DNS = DNSProxied
		case len(c.PublicIPs) == 0:
			st.DNS = DNSUnknown
		case allOurs:
			st.DNS = DNSOK
		default:
			st.DNS = DNSMismatch
		}
	}
	if st.DNS == DNSMissing || st.DNS == DNSMismatch || st.DNS == DNSError {
		st.TLS = TLSNotChecked
		return st
	}
	if st.DNS == DNSProxied {
		return c.checkProxied(ctx, domain, site, addrs, own, st)
	}
	if c.ProbeAddr == "" {
		st.TLS = TLSNotChecked
		st.TLSDetail = "probe address not configured"
		return st
	}
	observation := c.observeOriginTLS(ctx, domain)
	st.Expires, st.Issuer = observation.expires, observation.issuer
	st.TLS, st.TLSDetail = observation.state, observation.detail
	if own != nil && st.TLS == TLSPending && own.VerifyHostname(domain) == nil && time.Now().Before(own.NotAfter) {
		if leaf, err := c.Served(ctx, domain); err == nil && leaf.Equal(own) {
			st.TLS, st.TLSDetail = TLSReady, "valid until "+own.NotAfter.UTC().Format(time.DateOnly)
			st.Expires, st.Issuer = own.NotAfter, issuerName(own)
			st.Routed = c.probe(ctx, domain, site, false)
			return st
		}
	}
	st.Routed = c.probe(ctx, domain, site, st.TLS == TLSReady)
	return st
}

// tlsObservation is what a TLS connection to the origin through the web server showed.
type tlsObservation struct {
	state    string
	detail   string
	expires  time.Time
	issuer   string
	mismatch bool // a certificate was presented but it does not cover the name
}

// observeOriginTLS returns the certificate state and the certificate's facts. It only checks
// the certificate; the caller decides how it affects the domain's state.
func (c *Checker) observeOriginTLS(ctx context.Context, domain string) tlsObservation {
	d := tls.Dialer{Config: &tls.Config{ServerName: domain, RootCAs: c.RootCAs, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", c.ProbeAddr)
	if err == nil {
		defer conn.Close()
		cert := conn.(*tls.Conn).ConnectionState().PeerCertificates[0]
		expires, issuer := cert.NotAfter, issuerName(cert)
		// Renewal normally happens with a third of the lifetime left (90-day ACME certificates:
		// 30 days). Less than a tenth left means renewal is failing.
		if left, total := time.Until(cert.NotAfter), cert.NotAfter.Sub(cert.NotBefore); left < total/10 {
			return tlsObservation{state: TLSError, detail: fmt.Sprintf("certificate expires %s and was not renewed", cert.NotAfter.UTC().Format(time.DateOnly)), expires: expires, issuer: issuer}
		}
		return tlsObservation{state: TLSReady, detail: "valid until " + cert.NotAfter.UTC().Format(time.DateOnly), expires: expires, issuer: issuer}
	}
	var cve *tls.CertificateVerificationError
	var alert tls.AlertError
	switch {
	case errors.As(err, &cve) && len(cve.UnverifiedCertificates) > 0:
		leaf := cve.UnverifiedCertificates[0]
		expires, issuer := leaf.NotAfter, issuerName(leaf)
		mismatch := leaf.VerifyHostname(domain) != nil
		switch {
		case time.Now().After(leaf.NotAfter):
			return tlsObservation{state: TLSError, detail: "certificate expired on " + leaf.NotAfter.UTC().Format(time.DateOnly), expires: expires, issuer: issuer, mismatch: mismatch}
		case mismatch:
			// The proxy's default certificate: none issued for this domain yet.
			return tlsObservation{state: TLSPending, detail: "no certificate for this domain yet", mismatch: true}
		default:
			return tlsObservation{state: TLSPending, detail: "certificate not trusted yet (self-signed or staging issuer)", expires: expires, issuer: issuer}
		}
	case errors.As(err, &alert):
		return tlsObservation{state: TLSPending, detail: "no certificate for this domain yet"}
	default:
		return tlsObservation{state: TLSError, detail: "TLS connection failed"}
	}
}

func issuerName(cert *x509.Certificate) string {
	if len(cert.Issuer.Organization) > 0 {
		return cert.Issuer.Organization[0]
	}
	return cert.Issuer.CommonName
}

// probe asks origin, through the proxy, which site answers for the domain.
func (c *Checker) probe(ctx context.Context, domain, site string, verified bool) bool {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, c.ProbeAddr)
		},
		// Routing is checked even while the certificate is pending; validity was checked above.
		TLSClientConfig:   &tls.Config{ServerName: domain, RootCAs: c.RootCAs, InsecureSkipVerify: !verified},
		DisableKeepAlives: true,
	}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "https://"+domain+"/", nil)
	if err != nil {
		return false
	}
	req.Header.Set(manifest.ProbeHeader, c.ProbeToken)
	res, err := (&http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.Header.Get(manifest.SiteHeader) == site
}
