package control

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// Cloudflare Origin CA certificates (ADR-0017, P11.4): the key and the signing request are made
// here, Cloudflare signs, and the proxy provider serves the result for the site's domains.

const (
	// JobOriginCerts renews certificates and cleans up after deleted sites.
	JobOriginCerts = "cloudflare.origin_certs"

	originCertDays = 365
	// Renewal starts early: a removed token must be noticed long before visitors notice.
	originCertRenewBefore = 60 * 24 * time.Hour
)

// originCertWait is how long the proxy may take to serve a new certificate.
var originCertWait = 20 * time.Second

func originKeySecret(ref string) string { return "cloudflare.origin_key." + ref }

type originCert struct {
	SiteID     string
	AccountID  string
	CertID     string
	KeyRef     string
	Chain      string
	Hosts      []string
	NotAfter   int64
	CreatedAt  int64
	RenewError string
}

type originCertView struct {
	Hosts      []string `json:"hosts"`
	Uncovered  []string `json:"uncovered"` // domains of the site it does not cover
	ExpiresAt  int64    `json:"expires_at"`
	CreatedAt  int64    `json:"created_at"`
	RenewError string   `json:"renew_error,omitempty"`
}

func (c originCert) view(site publish.Site) *originCertView {
	v := &originCertView{Hosts: c.Hosts, Uncovered: []string{}, ExpiresAt: c.NotAfter, CreatedAt: c.CreatedAt, RenewError: c.RenewError}
	for _, d := range domainNames(site) {
		if !slices.Contains(c.Hosts, d) {
			v.Uncovered = append(v.Uncovered, d)
		}
	}
	return v
}

func (s *Server) originCerts(ctx context.Context) ([]originCert, error) {
	rows, err := s.db.W.QueryContext(ctx, `SELECT site_id, account_id, cert_id, key_ref, chain, hosts, not_after, created_at, renew_error
		FROM site_origin_certs ORDER BY site_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []originCert
	for rows.Next() {
		var c originCert
		var hosts string
		if err := rows.Scan(&c.SiteID, &c.AccountID, &c.CertID, &c.KeyRef, &c.Chain, &hosts, &c.NotAfter, &c.CreatedAt, &c.RenewError); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(hosts), &c.Hosts); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// originCertOf returns a site's certificate, or nil.
func (s *Server) originCertOf(ctx context.Context, siteID string) (*originCert, error) {
	all, err := s.originCerts(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range all {
		if c.SiteID == siteID {
			return &c, nil
		}
	}
	return nil, nil
}

// proxyCerts returns the certificates to serve, by site. One that cannot be used (its key is
// missing or damaged) is left out and logged: the site then gets a certificate from the proxy
// as before, instead of losing its route.
func (s *Server) proxyCerts(ctx context.Context) (map[string]*proxy.Certificate, error) {
	all, err := s.originCerts(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]*proxy.Certificate{}
	for _, c := range all {
		key, err := s.secrets.Get(ctx, originKeySecret(c.KeyRef))
		cert := &proxy.Certificate{Chain: c.Chain, Key: key}
		if err == nil {
			_, err = cert.Leaf()
		}
		if err != nil {
			s.log.Error("origin certificate cannot be used", "site", c.SiteID, "error", err)
			continue
		}
		out[c.SiteID] = cert
	}
	return out, nil
}

func (s *Server) saveOriginCert(ctx context.Context, c originCert) error {
	hosts, err := json.Marshal(c.Hosts)
	if err != nil {
		return err
	}
	_, err = s.db.W.ExecContext(ctx, `INSERT INTO site_origin_certs
		(site_id, account_id, cert_id, key_ref, chain, hosts, not_after, created_at, renew_error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(site_id) DO UPDATE SET account_id = excluded.account_id, cert_id = excluded.cert_id, key_ref = excluded.key_ref,
			chain = excluded.chain, hosts = excluded.hosts, not_after = excluded.not_after, created_at = excluded.created_at,
			renew_error = excluded.renew_error`,
		c.SiteID, c.AccountID, c.CertID, c.KeyRef, c.Chain, string(hosts), c.NotAfter, c.CreatedAt, c.RenewError)
	return err
}

// putOriginCert makes c the site's certificate (nil: none) in the database and in the proxy.
func (s *Server) putOriginCert(ctx context.Context, siteID string, c *originCert) error {
	var err error
	if c == nil {
		_, err = s.db.W.ExecContext(ctx, `DELETE FROM site_origin_certs WHERE site_id = ?`, siteID)
	} else {
		err = s.saveOriginCert(ctx, *c)
	}
	if err != nil {
		return err
	}
	_, applyErr, err := s.applyRoutes(ctx)
	return errors.Join(applyErr, err)
}

// originCertHosts picks the site's domains a certificate can be used for: those proxied by
// Cloudflare, in one account. Visitors of any other domain would get a certificate warning.
func (s *Server) originCertHosts(ctx context.Context, site publish.Site) (cfAccount, []string, error) {
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		return cfAccount{}, nil, err
	}
	if len(accounts) == 0 {
		return cfAccount{}, nil, &cloudflare.Error{Code: cloudflare.CodeNotConfigured}
	}
	zones, _, problems := s.collectCFZones(ctx, accounts)
	hosts := map[string][]string{}
	best := ""
	for _, d := range domainNames(site) {
		z, ok := matchCFZone(d, zones)
		if !ok {
			if len(problems) > 0 {
				// It may belong to the account that does not answer now.
				return cfAccount{}, nil, &cloudflare.Error{Code: problems[0].Error}
			}
			continue
		}
		proxied, found, err := s.cf.DNSProxied(ctx, z.Token, z.ID, d)
		if err != nil {
			return cfAccount{}, nil, err
		}
		if !found || !proxied {
			continue
		}
		hosts[z.AccountID] = append(hosts[z.AccountID], d)
		if best == "" || len(hosts[z.AccountID]) > len(hosts[best]) {
			best = z.AccountID
		}
	}
	for _, a := range accounts {
		if a.ID == best && best != "" {
			return a, hosts[best], nil
		}
	}
	return cfAccount{}, nil, &cloudflare.Error{Code: cloudflare.CodeCertNotProxied}
}

// requestOriginCert makes a key and has Cloudflare sign it.
func (s *Server) requestOriginCert(ctx context.Context, acct cfAccount, siteID string, hosts []string) (originCert, string, error) {
	fail := func(err error) (originCert, string, error) { return originCert{}, "", err }
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fail(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: hosts}, key)
	if err != nil {
		return fail(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return fail(err)
	}
	csr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}))
	res, err := s.cf.CreateOriginCertificate(ctx, acct.Token, csr, hosts, originCertDays)
	if err != nil {
		return fail(err)
	}
	leaf, err := proxy.Certificate{Chain: res.Certificate, Key: keyPEM}.Leaf()
	for _, h := range hosts {
		if err == nil {
			err = leaf.VerifyHostname(h)
		}
	}
	if err != nil {
		s.revokeOriginCert(ctx, acct.ID, res.ID)
		return fail(&cloudflare.Error{Code: cloudflare.CodeCertInvalid, Detail: "the issued certificate does not match the request"})
	}
	ref := make([]byte, 8)
	rand.Read(ref)
	return originCert{SiteID: siteID, AccountID: acct.ID, CertID: res.ID, KeyRef: hex.EncodeToString(ref), Chain: res.Certificate,
		Hosts: hosts, NotAfter: leaf.NotAfter.UnixMilli(), CreatedAt: time.Now().UnixMilli()}, keyPEM, nil
}

// originCertServed waits until the proxy presents c for all its hosts. Without a probe address it
// cannot be seen; then the proxy's answer has to be enough.
func (s *Server) originCertServed(ctx context.Context, c originCert) bool {
	if s.checker.ProbeAddr == "" {
		return true
	}
	block, _ := pem.Decode([]byte(c.Chain))
	if block == nil {
		return false
	}
	deadline := time.Now().Add(originCertWait)
	for _, h := range c.Hosts {
		for {
			leaf, err := s.checker.Served(ctx, h)
			if err == nil && string(leaf.Raw) == string(block.Bytes) {
				break
			}
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(250 * time.Millisecond)
		}
	}
	return true
}

// revokeOriginCert is best effort: the certificate is not used any more when this is called.
func (s *Server) revokeOriginCert(ctx context.Context, accountID, certID string) {
	accounts, err := s.cloudflareAccounts(ctx)
	if err != nil {
		s.log.Warn("origin certificate not revoked", "certificate", certID, "error", err)
		return
	}
	for _, a := range accounts {
		if a.ID == accountID {
			if err := s.cf.RevokeOriginCertificate(ctx, a.Token, certID); err != nil {
				s.log.Warn("origin certificate not revoked", "certificate", certID, "error", err)
			}
			return
		}
	}
	s.log.Warn("origin certificate not revoked: its account is not connected", "certificate", certID)
}

// issueOriginCert gets a certificate for the site and puts it in service, replacing an earlier one.
// When the proxy does not serve it, everything goes back to how it was.
func (s *Server) issueOriginCert(ctx context.Context, site publish.Site) (*originCert, error) {
	s.originCertMu.Lock()
	defer s.originCertMu.Unlock()
	if s.provider.Name() == "none" {
		return nil, &cloudflare.Error{Code: cloudflare.CodeCertNoProxy}
	}
	old, err := s.originCertOf(ctx, site.ID)
	if err != nil {
		return nil, err
	}
	acct, hosts, err := s.originCertHosts(ctx, site)
	if err != nil {
		return nil, err
	}
	c, key, err := s.requestOriginCert(ctx, acct, site.ID, hosts)
	if err != nil {
		return nil, err
	}
	if err := s.secrets.Set(ctx, originKeySecret(c.KeyRef), key); err != nil {
		s.revokeOriginCert(ctx, c.AccountID, c.CertID)
		return nil, err
	}
	err = s.putOriginCert(ctx, site.ID, &c)
	if err == nil && !s.originCertServed(ctx, c) {
		err = &cloudflare.Error{Code: cloudflare.CodeCertNotServed}
	}
	if err != nil {
		s.log.Error("origin certificate not in service; going back", "site", site.ID, "error", err)
		if back := s.putOriginCert(ctx, site.ID, old); back != nil {
			// The new certificate may still be in the proxy, so it must stay valid. The regular
			// reconcile keeps trying.
			s.log.Error("cannot restore the certificate before", "site", site.ID, "error", back)
			return nil, err
		}
		s.dropOriginCert(ctx, c)
		return nil, err
	}
	if old != nil {
		s.dropOriginCert(ctx, *old)
	}
	s.requestReconcile()
	return &c, nil
}

// dropOriginCert forgets a certificate that is no longer served.
func (s *Server) dropOriginCert(ctx context.Context, c originCert) {
	s.revokeOriginCert(ctx, c.AccountID, c.CertID)
	if err := s.secrets.Delete(ctx, originKeySecret(c.KeyRef)); err != nil {
		s.log.Error("cannot delete an origin certificate key", "site", c.SiteID, "error", err)
	}
}

// removeOriginCert takes the certificate out of service, then revokes it.
func (s *Server) removeOriginCert(ctx context.Context, siteID string) error {
	s.originCertMu.Lock()
	defer s.originCertMu.Unlock()
	c, err := s.originCertOf(ctx, siteID)
	if err != nil {
		return err
	}
	if c == nil {
		return &cloudflare.Error{Code: cloudflare.CodeCertNotFound}
	}
	if err := s.putOriginCert(ctx, siteID, nil); err != nil {
		// Still served: keep it, or it would be revoked while in use.
		return errors.Join(err, s.saveOriginCert(ctx, *c))
	}
	s.dropOriginCert(ctx, *c)
	s.requestReconcile()
	return nil
}

// originCertsJob renews what expires soon and cleans up after deleted sites. One failing site does
// not stop the others; failures are shown at the site and tried again the next day.
func (s *Server) originCertsJob(ctx context.Context, _ json.RawMessage) error {
	all, err := s.originCerts(ctx)
	if err != nil {
		return err
	}
	for _, c := range all {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		site, err := s.pub.Get(ctx, c.SiteID)
		if errors.Is(err, publish.ErrNotFound) {
			if err := s.removeOriginCert(ctx, c.SiteID); err != nil {
				s.log.Error("cannot remove the certificate of a deleted site", "site", c.SiteID, "error", err)
			}
			continue
		}
		if err != nil {
			return err
		}
		if time.Until(time.UnixMilli(c.NotAfter)) > originCertRenewBefore {
			continue
		}
		_, err = s.issueOriginCert(context.WithoutCancel(ctx), site)
		entry := audit.Entry{Actor: "system", Action: "cloudflare.certificate_renewed", Target: c.SiteID, Result: audit.OK}
		if err != nil {
			code := cloudflare.CodeOf(err)
			if code == "" {
				code = cloudflare.CodeAPI
			}
			entry.Result, entry.Details = audit.Failed, map[string]any{"error": code}
			s.log.Error("origin certificate not renewed", "site", c.SiteID, "error", err)
			if _, err := s.db.W.ExecContext(ctx, `UPDATE site_origin_certs SET renew_error = ? WHERE site_id = ?`, code, c.SiteID); err != nil {
				return err
			}
		}
		if err := s.audit.Record(ctx, entry); err != nil {
			s.log.Error("audit write failed", "error", err)
		}
	}
	return nil
}

func (s *Server) issueSiteCertificate(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	// Leaving the page must not stop between the proxy and the database.
	c, err := s.issueOriginCert(context.WithoutCancel(r.Context()), site)
	details := map[string]any{}
	if c != nil {
		details["hosts"] = c.Hosts
	}
	s.audited(r, "cloudflare.certificate_issued", site.ID, err, details)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, c.view(site))
}

func (s *Server) removeSiteCertificate(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	site, err := s.pub.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	err = s.removeOriginCert(context.WithoutCancel(r.Context()), site.ID)
	s.audited(r, "cloudflare.certificate_removed", site.ID, err, nil)
	if err != nil {
		s.writeCloudflareError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}
