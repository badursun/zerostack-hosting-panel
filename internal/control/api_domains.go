package control

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// retryPause limits certificate requests per domain: certificate authorities allow only a
// few failed attempts per hour.
const retryPause = 15 * time.Minute

// retryGate remembers when a certificate was last requested again for a domain.
type retryGate struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// take reserves an attempt, or returns how long to wait.
func (g *retryGate) take(domain string, now time.Time) time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	if wait := g.last[domain].Add(retryPause).Sub(now); wait > 0 {
		return wait
	}
	if g.last == nil {
		g.last = map[string]time.Time{}
	}
	g.last[domain] = now
	return 0
}

func (s *Server) domainRoutes() []route {
	return []route{
		{http.MethodPost, "/api/sites/{id}/domains/check", true, s.checkDomains},
		{http.MethodPost, "/api/sites/{id}/domains/{domain}/certificate", true, s.retryCertificate},
	}
}

// siteRoute returns the desired routes and the index of one site's route in them.
func (s *Server) siteRoute(ctx context.Context, id string) ([]proxy.Route, int, error) {
	routes, err := s.desiredRoutes(ctx)
	if err != nil {
		return nil, -1, err
	}
	i := slices.IndexFunc(routes, func(r proxy.Route) bool { return r.Site == id })
	if i < 0 || id == proxy.PreviewSite {
		return nil, -1, publish.ErrNotFound
	}
	return routes, i, nil
}

// checkDomains re-applies the routes and looks at the site's DNS and certificates now.
func (s *Server) checkDomains(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	id := r.PathValue("id")
	routes, i, err := s.siteRoute(r.Context(), id)
	if err == nil {
		err = s.observe(r.Context(), routes[i], routes[i].Domains, s.applyRoutes(r.Context(), routes))
	}
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.getSite(w, r)
}

// retryCertificate makes the proxy start over for one domain: its name is taken out of the
// route and put back, which makes Caddy and Traefik request a certificate immediately
// instead of waiting for their own backoff. A domain with a valid certificate is refused:
// the proxy renews those by itself and the site would be offline for a moment.
func (s *Server) retryCertificate(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	id, domain := r.PathValue("id"), r.PathValue("domain")
	err := s.restartCertificate(r.Context(), id, domain)
	s.audited(r, "domain.certificate", id, err, map[string]any{"domain": domain})
	if err != nil {
		s.writeDomainError(w, r, err)
		return
	}
	s.getSite(w, r)
}

func (s *Server) restartCertificate(ctx context.Context, id, domain string) error {
	if s.provider.Name() == "none" {
		return &publish.Error{Code: "domain.no_proxy"}
	}
	routes, i, err := s.siteRoute(ctx, id)
	if err != nil {
		return err
	}
	if !slices.Contains(routes[i].Domains, domain) {
		return publish.ErrNotFound
	}
	switch st := s.checker.Check(ctx, domain, id); {
	case st.DNS == proxy.DNSMissing || st.DNS == proxy.DNSMismatch || st.DNS == proxy.DNSError:
		return &publish.Error{Code: "domain.dns_first"}
	case st.TLS == proxy.TLSReady:
		return &publish.Error{Code: "domain.certificate_valid"}
	}
	if wait := s.retries.take(domain, time.Now()); wait > 0 {
		return &publish.Error{Code: "domain.certificate_wait", Params: map[string]any{"minutes": int(wait.Minutes()) + 1}}
	}

	// From here the route must come back even if the browser goes away.
	ctx = context.WithoutCancel(ctx)
	without := slices.Clone(routes)
	without[i].Domains = slices.DeleteFunc(slices.Clone(routes[i].Domains), func(d string) bool { return d == domain })
	if len(without[i].Domains) == 0 {
		without = slices.Delete(without, i, i+1)
	}
	s.proxyMu.Lock()
	removeErr := s.provider.Apply(ctx, without)
	if s.provider.Name() == "traefik" {
		time.Sleep(s.proxySettle) // Traefik batches file changes; let it see the removal
	}
	applyErr := s.provider.Apply(ctx, routes)
	s.proxyMu.Unlock()
	if err := errors.Join(removeErr, applyErr); err != nil {
		s.log.Error("certificate retry failed", "domain", domain, "error", err)
		s.requestReconcile()
	}
	return s.observe(ctx, routes[i], []string{domain}, applyErr)
}
