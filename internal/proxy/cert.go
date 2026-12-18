package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"regexp"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// CertPrefix starts every certificate identifier ZeroStack owns in a proxy.
const CertPrefix = "zerostack-cert-"

// Certificate is a certificate the proxy serves for a site's domains instead of obtaining its
// own (Cloudflare Origin CA, ADR-0017). Key is secret: it must not reach logs or errors.
type Certificate struct {
	Chain string // PEM
	Key   string // PEM
}

// Leaf parses the pair and returns its first certificate.
func (c Certificate) Leaf() (*x509.Certificate, error) {
	pair, err := tls.X509KeyPair([]byte(c.Chain), []byte(c.Key))
	if err != nil {
		// The cause may quote input; the fact is enough.
		return nil, errors.New("certificate and key do not form a valid pair")
	}
	return x509.ParseCertificate(pair.Certificate[0])
}

// CertID is the stable identifier of a site's certificate in the proxy.
func CertID(site string) string { return CertPrefix + site }

var siteFromCertID = regexp.MustCompile(`^` + CertPrefix + `(s_[0-9A-Za-z]{1,64})$`)

// SiteOfCert returns the site of a ZeroStack certificate ID, or "" for anything else.
func SiteOfCert(id string) string {
	m := siteFromCertID.FindStringSubmatch(id)
	if m == nil {
		return ""
	}
	return m[1]
}

// Served returns the certificate the proxy presents for domain, trusted or not.
func (c *Checker) Served(ctx context.Context, domain string) (*x509.Certificate, error) {
	if c.ProbeAddr == "" {
		return nil, errors.New("probe address not configured")
	}
	if !manifest.ValidHost(domain) {
		return nil, errors.New("invalid domain")
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	// Only looks at the certificate; nothing is sent over this connection.
	d := tls.Dialer{NetDialer: &net.Dialer{}, Config: &tls.Config{ServerName: domain, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}}
	conn, err := d.DialContext(ctx, "tcp", c.ProbeAddr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return conn.(*tls.Conn).ConnectionState().PeerCertificates[0], nil
}
