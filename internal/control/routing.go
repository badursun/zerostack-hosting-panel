package control

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/caddy"
	"github.com/badursun/zerostack-hosting-panel/internal/proxy/traefik"
)

// ProxyProvider builds the configured proxy provider (the same one control uses).
func ProxyProvider(cfg *config.Config) (proxy.Provider, error) { return newProvider(cfg) }

// newProvider builds the configured proxy provider.
func newProvider(cfg *config.Config) (proxy.Provider, error) {
	formsUpstream := strings.TrimSpace(cfg.FormsUpstream)
	if strings.EqualFold(formsUpstream, "off") {
		formsUpstream = ""
	} else if formsUpstream == "" {
		formsUpstream = proxy.FormsUpstreamFromOrigin(cfg.OriginUpstream)
	}
	switch cfg.Proxy {
	case "caddy":
		p, err := caddy.New(cfg.CaddyAdmin, cfg.CaddyServer, cfg.OriginUpstream)
		if err != nil {
			return nil, err
		}
		p.FormsUpstream = formsUpstream
		return p, nil
	case "traefik":
		var eps []string
		for e := range strings.SplitSeq(cfg.TraefikEntryPoints, ",") {
			if e = strings.TrimSpace(e); e != "" {
				eps = append(eps, e)
			}
		}
		p, err := traefik.New(cfg.TraefikDir, eps, cfg.TraefikCertResolver, cfg.OriginUpstream, cfg.TraefikAPI)
		if err != nil {
			return nil, err
		}
		p.FormsUpstream = formsUpstream
		return p, nil
	default:
		return proxy.None{}, nil
	}
}

func newChecker(cfg *config.Config, token string) (*proxy.Checker, error) {
	ips, err := proxy.ParseIPs(cfg.PublicIPs)
	if err != nil {
		return nil, err
	}
	var roots *x509.CertPool
	if cfg.ProbeCAFile != "" {
		pem, err := os.ReadFile(cfg.ProbeCAFile)
		if err != nil {
			return nil, fmt.Errorf("ZEROSTACK_PROBE_CA_FILE: %w", err)
		}
		if roots, err = x509.SystemCertPool(); err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("ZEROSTACK_PROBE_CA_FILE contains no certificates")
		}
	}
	checker := proxy.NewChecker(ips, cfg.ProbeAddr, roots, token)
	baseLookup := checker.LookupIP
	resolver := net.DefaultResolver
	if server := strings.TrimSpace(cfg.DNSServer); server != "" {
		resolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", server)
		}}
		baseLookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return resolver.LookupNetIP(ctx, "ip", host)
		}
	}
	// Ask the domain's authoritative nameservers first so a local resolver's negative cache
	// (for example systemd-resolved after Cloudflare created a record) cannot hide a change.
	checker.LookupIP = proxy.AuthoritativeLookupWithResolver(baseLookup, resolver)
	return checker, nil
}

// desiredRoutes reads the routes every published site should have.
func (s *Server) desiredRoutes(ctx context.Context) ([]proxy.Route, error) {
	certs, err := s.proxyCerts(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.R.QueryContext(ctx, `SELECT d.site_id, d.domain, s.forms_enabled FROM site_domains d JOIN sites s ON s.id = d.site_id
		WHERE s.deleted_at IS NULL AND s.current_generation > 0 ORDER BY d.site_id, d.is_primary DESC, d.domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []proxy.Route
	for rows.Next() {
		var site, domain string
		var formsEnabled int
		if err := rows.Scan(&site, &domain, &formsEnabled); err != nil {
			return nil, err
		}
		if n := len(out); n == 0 || out[n-1].Site != site {
			out = append(out, proxy.Route{Site: site, Cert: certs[site], NoForms: formsEnabled == 0})
		}
		out[len(out)-1].Domains = append(out[len(out)-1].Domains, domain)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The preview host routes to origin like a site (ADR-0010).
	if s.cfg.PreviewHost != "" {
		out = append(out, proxy.Route{Site: proxy.PreviewSite, Domains: []string{s.cfg.PreviewHost}, NoForms: true})
	}
	return out, nil
}

// JobDomainObserve records the observed DNS, TLS and routing state of each domain. It is a
// separate job kind so a slow DNS lookup never holds up applying routes for the next change.
const JobDomainObserve = "domain.observe"

type observePayload struct {
	ApplyError string `json:"apply_error,omitempty"`
}

// reconcile applies every site's routes to the proxy and queues a separate domain observation.
// Proxy failures are recorded per domain; published content and other applications' routes are
// never touched.
func (s *Server) reconcile(ctx context.Context, _ json.RawMessage) error {
	_, applyErr, err := s.applyRoutes(ctx)
	if err != nil {
		return err
	}
	s.requestObserve(applyErr)
	return applyErr // retried with backoff by the job runner
}

func (s *Server) requestObserve(applyErr error) {
	payload := observePayload{}
	if applyErr != nil {
		payload.ApplyError = sanitize(applyErr.Error())
	}
	if _, err := s.jobs.Enqueue(context.Background(), JobDomainObserve, "pending", payload, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.log.Error("cannot queue domain observation", "error", err)
	}
}

// observeJob observes the domains of every published site after a route change.
func (s *Server) observeJob(ctx context.Context, raw json.RawMessage) error {
	var payload observePayload
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &payload); err != nil {
			return err
		}
	}
	var applyErr error
	if payload.ApplyError != "" {
		applyErr = errors.New(payload.ApplyError)
	}
	routes, err := s.desiredRoutes(ctx)
	if err != nil {
		return err
	}
	for _, r := range routes {
		if r.Site == proxy.PreviewSite {
			continue // no site_domains rows to update
		}
		if err := s.observe(ctx, r, r.Domains, applyErr); err != nil {
			return err
		}
	}
	return nil
}

// applyRoutes makes the proxy match the database, one change at a time. The routes are read
// under the lock: applying a list read earlier could drop a route added in between.
func (s *Server) applyRoutes(ctx context.Context) (routes []proxy.Route, applyErr, err error) {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if routes, err = s.desiredRoutes(ctx); err != nil {
		return nil, nil, err
	}
	if applyErr = s.provider.Apply(ctx, routes); applyErr != nil {
		s.log.Error("proxy apply failed", "provider", s.provider.Name(), "error", applyErr)
	}
	return routes, applyErr, nil
}

// ownCert is the certificate ZeroStack installed for a route, or nil.
func ownCert(r proxy.Route) *x509.Certificate {
	if r.Cert == nil {
		return nil
	}
	leaf, _ := r.Cert.Leaf()
	return leaf
}

// observe records the real proxy, DNS and TLS state of a route's domains.
func (s *Server) observe(ctx context.Context, r proxy.Route, domains []string, applyErr error) error {
	proxyState, proxyErr := "applied", ""
	if ok, err := s.provider.Inspect(ctx, r); err != nil || !ok {
		proxyState, proxyErr = "error", "route missing in proxy"
		if err != nil {
			proxyErr = sanitize(err.Error())
		} else if applyErr != nil {
			proxyErr = sanitize(applyErr.Error())
		}
	}
	if s.provider.Name() == "none" {
		proxyState = "manual"
	}
	own := ownCert(r)
	truthCh := make(chan map[string]cfDNSTruth, 1)
	go func() { truthCh <- s.cfDNSTruthForDomains(ctx, domains) }()
	checked := make([]proxy.DomainState, len(domains))
	for i, d := range domains {
		checked[i] = s.checker.CheckCert(ctx, d, r.Site, own)
	}
	truths := <-truthCh
	now := s.nowTime()
	for i, d := range domains {
		st := checked[i]
		propagatingSince := int64(-1) // preserve the stored value without fresh truth
		if truth, ok := truths[d]; ok {
			propagatingSince = 0
			if truth.Known && truth.Correct && truth.UpdatedAt.IsZero() {
				expected := proxy.DNSOK
				if truth.Proxied {
					expected = proxy.DNSProxied
				}
				if st.DNS != expected {
					// The public answer started differing from the correct Cloudflare record:
					// remember when that started until public DNS matches again.
					var since int64
					if err := s.db.R.QueryRowContext(ctx, `SELECT dns_propagating_since FROM site_domains WHERE domain = ? AND site_id = ?`, d, r.Site).Scan(&since); err != nil {
						since = 0
					}
					if since <= 0 {
						since = now.UnixMilli()
					}
					truth.UpdatedAt = time.UnixMilli(since)
					propagatingSince = since
				}
			}
			applyCFDNSTruth(&st, truth, now)
		}
		lastErr := proxyErr
		if !st.Routed && st.TLS != proxy.TLSNotChecked && s.checker.ProbeAddr != "" && st.Edge != proxy.EdgeStateError && proxyState != "error" {
			// TLS answered but origin did not identify this site behind the proxy.
			lastErr = "proxy does not forward this domain to origin yet"
		}
		var expires any
		if !st.Expires.IsZero() {
			expires = st.Expires.UnixMilli()
		}
		edgeDeep := 0
		if st.EdgeDeep {
			edgeDeep = 1
		}
		if _, err := s.db.W.ExecContext(ctx, `UPDATE site_domains SET proxy_state = ?, tls_state = ?, dns_state = ?, dns_detail = ?,
			tls_expires_at = ?, tls_issuer = ?, tls_edge_state = ?, tls_edge_error = ?, tls_edge_deep = ?, tls_edge_zone = ?,
			tls_origin_state = ?, dns_propagating_since = CASE WHEN ? < 0 THEN dns_propagating_since ELSE ? END,
			last_error = ?, checked_at = ? WHERE domain = ? AND site_id = ?`,
			proxyState, st.TLS, st.DNS, st.DNSDetail, expires, st.Issuer, st.Edge, st.EdgeReason, edgeDeep, st.EdgeZone,
			st.Origin, propagatingSince, propagatingSince, firstNonEmpty(lastErr, detailIfProblem(st.TLS, st.TLSDetail)),
			time.Now().UnixMilli(), d, r.Site); err != nil {
			return err
		}
	}
	return nil
}

func detailIfProblem(state, detail string) string {
	if state == proxy.TLSReady {
		return ""
	}
	return detail
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// sanitize keeps provider errors short and free of URLs with credentials.
func sanitize(s string) string {
	if i := strings.Index(s, "://"); i >= 0 {
		if at := strings.Index(s[i:], "@"); at >= 0 && at < 64 {
			s = s[:i+3] + "…" + s[i+at:]
		}
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// requestReconcile queues a reconcile; repeated requests collapse into one pending job.
func (s *Server) requestReconcile() {
	if _, err := s.jobs.Enqueue(context.Background(), "proxy.reconcile", "pending", struct{}{}, time.Time{}); err != nil && !errors.Is(err, jobs.ErrDuplicate) {
		s.log.Error("cannot queue proxy reconcile", "error", err)
	}
}
