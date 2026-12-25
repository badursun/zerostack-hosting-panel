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
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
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
		{http.MethodGet, "/api/domains/twin", true, s.domainTwin},
		{http.MethodPost, "/api/sites/{id}/domains/check", true, s.checkDomains},
		{http.MethodPost, "/api/sites/{id}/domains/{domain}/certificate", true, s.retryCertificate},
	}
}

// release gives an attempt back when no request reached the certificate authority.
func (g *retryGate) release(domain string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.last, domain)
}

// routeOf finds one site's route.
func routeOf(routes []proxy.Route, id string) (int, error) {
	i := slices.IndexFunc(routes, func(r proxy.Route) bool { return r.Site == id })
	if i < 0 || id == proxy.PreviewSite {
		return -1, publish.ErrNotFound
	}
	return i, nil
}

// checkDomains re-applies the routes and looks at the site's DNS and certificates now.
func (s *Server) checkDomains(w http.ResponseWriter, r *http.Request) {
	extendDeadlines(w)
	id := r.PathValue("id")
	routes, applyErr, err := s.applyRoutes(r.Context())
	if err == nil {
		var i int
		if i, err = routeOf(routes, id); err == nil {
			err = s.observe(r.Context(), routes[i], routes[i].Domains, applyErr)
		}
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
	routes, err := s.desiredRoutes(ctx)
	if err != nil {
		return err
	}
	at, err := routeOf(routes, id)
	if err != nil {
		return err
	} else if !slices.Contains(routes[at].Domains, domain) {
		return publish.ErrNotFound
	}
	switch st := s.checkDomainState(ctx, domain, id, ownCert(routes[at])); {
	case st.DNS == proxy.DNSMissing || st.DNS == proxy.DNSMismatch || st.DNS == proxy.DNSError ||
		st.DNS == proxy.DNSPropagating || st.DNS == proxy.DNSPropagatingStale:
		return &publish.Error{Code: "domain.dns_first"}
	case st.Edge == proxy.EdgeStateError:
		return &publish.Error{Code: "domain.cloudflare_edge", Params: map[string]any{"reason": st.EdgeReason}}
	case st.TLS == proxy.TLSReady:
		return &publish.Error{Code: "domain.certificate_valid"}
	}
	if wait := s.retries.take(domain, time.Now()); wait > 0 {
		return &publish.Error{Code: "domain.certificate_wait", Params: map[string]any{"minutes": int(wait.Minutes()) + 1}}
	}

	// From here the route must come back even if the browser goes away.
	ctx = context.WithoutCancel(ctx)
	removeErr := s.withdrawDomain(ctx, id, domain)
	routes, applyErr, err := s.applyRoutes(ctx)
	if failed := errors.Join(removeErr, applyErr, err); failed != nil {
		s.log.Error("certificate retry failed", "domain", domain, "error", failed)
		s.retries.release(domain)
		s.requestReconcile() // keeps trying until the proxy has the route again
		if err != nil {
			return err
		}
	}
	i, err := routeOf(routes, id)
	if err != nil {
		return err
	}
	if err := s.observe(ctx, routes[i], []string{domain}, applyErr); err != nil {
		return err
	}
	if removeErr != nil || applyErr != nil {
		return &publish.Error{Code: "domain.proxy_failed"}
	}
	return nil
}

// withdrawDomain takes one domain out of the proxy and leaves every other route as it is.
func (s *Server) withdrawDomain(ctx context.Context, id, domain string) error {
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	routes, err := s.desiredRoutes(ctx)
	if err != nil {
		return err
	}
	i, err := routeOf(routes, id)
	if err != nil {
		return err
	}
	routes[i].Domains = slices.DeleteFunc(routes[i].Domains, func(d string) bool { return d == domain })
	if len(routes[i].Domains) == 0 {
		routes = slices.Delete(routes, i, i+1)
	}
	if err := s.provider.Apply(ctx, routes); err != nil {
		return err
	}
	if s.provider.Name() == "traefik" {
		time.Sleep(s.proxySettle) // Traefik batches file changes; let it see the removal
	}
	return nil
}

// domainTwin tells the forms whether a name has a www twin (www.<apex> for an apex, the apex for
// www.<apex>) and whether that twin is still free, so they can offer "Also answer www". A name
// that is not valid simply has no twin here; the form explains the name itself.
func (s *Server) domainTwin(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"domain": "", "twin": "", "twin_display": "", "twin_free": false}
	d, err := sites.NormalizeDomain(r.URL.Query().Get("domain"))
	if err == nil {
		out["domain"] = d
		if twin := sites.WWWTwin(d); twin != "" {
			free, err := s.pub.FreeTwin(r.Context(), d)
			if err != nil {
				s.writeDomainError(w, r, err)
				return
			}
			out["twin"], out["twin_display"], out["twin_free"] = twin, sites.DisplayDomain(twin), free != ""
		}
	}
	writeJSON(w, http.StatusOK, out)
}
