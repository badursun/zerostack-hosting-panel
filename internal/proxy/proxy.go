// Package proxy keeps the operator's existing reverse proxy (Caddy or Traefik) routing each
// site's domains to the static origin. Providers only ever create, change or delete routes
// that carry ZeroStack's own identifiers; everything else in the proxy is left alone.
package proxy

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// PreviewSite is the pseudo-site whose route serves the preview host (ADR-0010).
const PreviewSite = "s_preview"

// RoutePrefix starts every route identifier ZeroStack owns.
const RoutePrefix = "zerostack-site-"

// FormsPathPrefix is the only path prefix a site's proxy sends to the forms listener.
const FormsPathPrefix = "/_zerostack/"

// FormsUpstreamFromOrigin derives the forms listener's proxy address from the origin address
// for installations that predate ZEROSTACK_FORMS_UPSTREAM: origin -> control on port 8082
// (http://zerostack-origin:8081 becomes http://zerostack-control:8082,
// http://origin:8081 becomes http://control:8082, http://127.0.0.1:8081 stays loopback).
func FormsUpstreamFromOrigin(origin string) string {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := u.Hostname()
	switch {
	case host == "origin":
		host = "control"
	case strings.HasSuffix(host, "-origin"):
		host = strings.TrimSuffix(host, "-origin") + "-control"
	}
	return u.Scheme + "://" + net.JoinHostPort(host, "8082")
}

// Route is the desired routing of one site.
type Route struct {
	Site    string
	Domains []string // validated, normalized ASCII host names
	// NoForms keeps the /_zerostack/ path on origin (forms off for this site).
	NoForms bool
	// Cert, when set, is served for the domains it covers. The proxy keeps obtaining its own
	// certificates for the others.
	Cert *Certificate
}

// ID is the stable identifier of the route in the proxy.
func (r Route) ID() string { return RoutePrefix + r.Site }

// Validate re-checks everything that ends up in proxy configuration, so no value can inject
// configuration even if it slipped past earlier validation.
func (r Route) Validate() error {
	if !content.ValidSiteID(r.Site) {
		return fmt.Errorf("invalid site id %q", r.Site)
	}
	if len(r.Domains) == 0 {
		return fmt.Errorf("site %s has no domains", r.Site)
	}
	for _, d := range r.Domains {
		if !manifest.ValidHost(d) {
			return fmt.Errorf("invalid domain %q", d)
		}
	}
	if r.Cert != nil {
		if _, err := r.Cert.Leaf(); err != nil {
			return fmt.Errorf("site %s: %w", r.Site, err)
		}
	}
	return nil
}

var siteFromID = regexp.MustCompile(`^` + RoutePrefix + `(s_[0-9A-Za-z]{1,64})$`)

// SiteOf returns the site of a ZeroStack route ID, or "" for anything else.
func SiteOf(id string) string {
	m := siteFromID.FindStringSubmatch(id)
	if m == nil {
		return ""
	}
	return m[1]
}

// Provider manages ZeroStack's routes in one reverse proxy.
type Provider interface {
	Name() string
	// Apply makes the proxy match desired exactly for ZeroStack's routes: creates and updates
	// the listed ones and removes ZeroStack routes of sites that are not listed. Idempotent.
	Apply(ctx context.Context, desired []Route) error
	// Inspect reports whether a site's route exists and matches.
	Inspect(ctx context.Context, r Route) (bool, error)
}

// None is used when the operator routes domains by hand.
type None struct{}

func (None) Name() string                                 { return "none" }
func (None) Apply(context.Context, []Route) error         { return nil }
func (None) Inspect(context.Context, Route) (bool, error) { return true, nil }

func sameDomains(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// SameDomains reports whether two domain lists contain the same names.
func SameDomains(a, b []string) bool { return sameDomains(a, b) }
