// Package caddy manages ZeroStack's routes through an existing Caddy's Admin API. Routes are
// objects tagged "@id": "zerostack-site-<site id>" in one HTTP server; nothing else in the
// configuration is read for writing, replaced or reloaded.
package caddy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// Provider talks to the Caddy Admin API.
type Provider struct {
	Admin    string // e.g. http://caddy:2019
	Server   string // HTTP server name in Caddy's config, e.g. srv0
	Upstream string // origin dial address, host:port
	// FormsUpstream is the forms listener dial address (host:port or URL). Empty keeps the
	// route as a direct origin route; set it to route /_zerostack/* to forms instead.
	FormsUpstream string
	Client        *http.Client
}

// New validates the settings.
func New(admin, server, upstream string) (*Provider, error) {
	u, err := url.Parse(admin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("ZEROSTACK_CADDY_ADMIN must be an http(s) URL, got %q", admin)
	}
	if server == "" || strings.ContainsAny(server, "/?#") {
		return nil, fmt.Errorf("ZEROSTACK_CADDY_SERVER is required")
	}
	upstream, err = dialTarget(upstream)
	if err != nil {
		return nil, fmt.Errorf("origin upstream must be host:port, got %q", upstream)
	}
	return &Provider{Admin: strings.TrimSuffix(admin, "/"), Server: server, Upstream: upstream,
		// Caddy closes admin connections when it reloads its configuration, which every change
		// does; a reused keep-alive connection would fail with EOF.
		Client: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}, nil
}

func dialTarget(raw string) (string, error) {
	if strings.Contains(raw, "://") {
		raw = strings.SplitN(raw, "://", 2)[1]
	}
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" || !strings.Contains(raw, ":") {
		return "", fmt.Errorf("not host:port")
	}
	return raw, nil
}

func (p *Provider) formsTarget() (string, error) {
	raw := strings.TrimSpace(p.FormsUpstream)
	if raw == "" {
		return "", nil
	}
	dial, err := dialTarget(raw)
	if err != nil {
		return "", fmt.Errorf("forms upstream must be host:port or URL, got %q", p.FormsUpstream)
	}
	return dial, nil
}

func (p *Provider) formsDial() string {
	dial, _ := p.formsTarget()
	return dial
}

func (p *Provider) Name() string { return "caddy" }

type route struct {
	ID       string           `json:"@id,omitempty"`
	Match    []map[string]any `json:"match,omitempty"`
	Handle   []map[string]any `json:"handle,omitempty"`
	Terminal bool             `json:"terminal,omitempty"`
}

func (p *Provider) build(r proxy.Route) route {
	forms := p.formsDial()
	if forms == "" || r.Site == proxy.PreviewSite || r.NoForms {
		return route{
			ID:    r.ID(),
			Match: []map[string]any{{"host": r.Domains}},
			Handle: []map[string]any{{
				"handler":   "reverse_proxy",
				"upstreams": []map[string]any{{"dial": p.Upstream}},
			}},
			Terminal: true,
		}
	}
	// Only /_zerostack/* goes to the forms listener; every other path stays on the origin.
	// The forms route is first and terminal, so the catch-all origin handle never sees it.
	return route{
		ID:    r.ID(),
		Match: []map[string]any{{"host": r.Domains}},
		Handle: []map[string]any{{
			"handler": "subroute",
			"routes": []map[string]any{
				{
					"match": []map[string]any{{"path": []string{proxy.FormsPathPrefix + "*"}}},
					"handle": []map[string]any{{
						"handler":   "reverse_proxy",
						"upstreams": []map[string]any{{"dial": forms}},
					}},
					"terminal": true,
				},
				{
					"handle": []map[string]any{{
						"handler":   "reverse_proxy",
						"upstreams": []map[string]any{{"dial": p.Upstream}},
					}},
				},
			},
		}},
		Terminal: true,
	}
}

func (p *Provider) do(ctx context.Context, method, path string, body any) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.Admin+path, rd)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.Client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("caddy admin API unreachable: %w", err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return res.StatusCode, b, nil
}

func (p *Provider) routesPath() string {
	return "/config/apps/http/servers/" + url.PathEscape(p.Server) + "/routes"
}

// ourRoutes lists ZeroStack's routes currently in the server (site → route).
func (p *Provider) ourRoutes(ctx context.Context) (map[string]route, error) {
	code, body, err := p.do(ctx, http.MethodGet, p.routesPath(), nil)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound || (code == http.StatusOK && strings.TrimSpace(string(body)) == "null") {
		return map[string]route{}, nil
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("caddy: reading routes of server %q: HTTP %d: %s", p.Server, code, snippet(body))
	}
	var all []route
	if err := json.Unmarshal(body, &all); err != nil {
		return nil, fmt.Errorf("caddy: unexpected routes JSON: %w", err)
	}
	out := map[string]route{}
	for _, r := range all {
		if site := proxy.SiteOf(r.ID); site != "" {
			out[site] = r
		}
	}
	return out, nil
}

func hostsOf(r route) []string {
	if len(r.Match) == 0 {
		return nil
	}
	raw, _ := json.Marshal(r.Match[0]["host"])
	var hosts []string
	_ = json.Unmarshal(raw, &hosts)
	return hosts
}

func jsonNormalize(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

func jsonSubset(want, have any) bool {
	switch w := want.(type) {
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			return false
		}
		for k, wv := range w {
			hv, exists := h[k]
			if !exists || !jsonSubset(wv, hv) {
				return false
			}
		}
		return true
	case []any:
		h, ok := have.([]any)
		if !ok || len(h) != len(w) {
			return false
		}
		for i := range w {
			if !jsonSubset(w[i], h[i]) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(want, have)
	}
}

func (p *Provider) matches(have route, want route) bool {
	if !proxy.SameDomains(hostsOf(have), hostsOf(want)) {
		return false
	}
	return jsonSubset(jsonNormalize(want.Handle), jsonNormalize(have.Handle))
}

const (
	tlsPath   = "/config/apps/tls"
	certsPath = tlsPath + "/certificates"
	pemPath   = certsPath + "/load_pem"
)

type loadedCert struct {
	ID          string   `json:"@id,omitempty"`
	Certificate string   `json:"certificate"`
	Key         string   `json:"key"`
	Tags        []string `json:"tags,omitempty"`
}

// ourCerts lists the certificates ZeroStack loaded (site → certificate).
func (p *Provider) ourCerts(ctx context.Context) (map[string]loadedCert, error) {
	code, body, err := p.do(ctx, http.MethodGet, pemPath, nil)
	if err != nil {
		return nil, err
	}
	out := map[string]loadedCert{}
	// Caddy answers 400 ("invalid traversal path") while the tls app has no certificates.
	if code != http.StatusOK || strings.TrimSpace(string(body)) == "null" {
		if code == http.StatusOK || code == http.StatusNotFound || code == http.StatusBadRequest {
			return out, nil
		}
		return nil, fmt.Errorf("caddy: reading certificates: HTTP %d", code)
	}
	var all []loadedCert
	if err := json.Unmarshal(body, &all); err != nil {
		return nil, errors.New("caddy: unexpected certificates JSON") // the body holds keys
	}
	for _, c := range all {
		if site := proxy.SiteOfCert(c.ID); site != "" {
			out[site] = c
		}
	}
	return out, nil
}

// setCert loads or replaces a site's certificate. Errors never quote Caddy's answer or the
// request, because both can contain the private key.
func (p *Provider) setCert(ctx context.Context, site string, c proxy.Certificate, exists bool) error {
	want := loadedCert{ID: proxy.CertID(site), Certificate: c.Chain, Key: c.Key}
	type step struct {
		method, path string
		body         any
	}
	// PUT inserts into an array and creates a missing key, but never replaces an existing one:
	// if a parent is missing, the next step creates it without touching other settings.
	steps := []step{
		{http.MethodPut, pemPath + "/0", want},
		{http.MethodPut, pemPath, []loadedCert{want}},
		{http.MethodPut, certsPath, map[string]any{"load_pem": []loadedCert{want}}},
		{http.MethodPut, tlsPath, map[string]any{"certificates": map[string]any{"load_pem": []loadedCert{want}}}},
	}
	if exists {
		steps = []step{{http.MethodPatch, "/id/" + want.ID, want}}
	}
	code := 0
	for _, st := range steps {
		var err error
		if code, _, err = p.do(ctx, st.method, st.path, st.body); err != nil {
			return err
		}
		if code == http.StatusOK {
			return nil
		}
	}
	return fmt.Errorf("caddy: loading the certificate of %s: HTTP %d", site, code)
}

// Apply creates, updates and removes ZeroStack's routes and certificates only.
func (p *Provider) Apply(ctx context.Context, desired []proxy.Route) error {
	if _, err := p.formsTarget(); err != nil {
		return err
	}
	current, err := p.ourRoutes(ctx)
	if err != nil {
		return err
	}
	certs, err := p.ourCerts(ctx)
	if err != nil {
		return err
	}
	var errs []error
	// Certificates come first: for a name it already has one for, Caddy does not ask a CA.
	withCert := map[string]bool{}
	for _, r := range desired {
		if r.Cert == nil || r.Validate() != nil {
			continue
		}
		withCert[r.Site] = true
		have, exists := certs[r.Site]
		if !exists || have.Certificate != r.Cert.Chain || have.Key != r.Cert.Key {
			errs = append(errs, p.setCert(ctx, r.Site, *r.Cert, exists))
		}
	}
	wanted := map[string]bool{}
	for _, r := range desired {
		if err := r.Validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		wanted[r.Site] = true
		want := p.build(r)
		have, exists := current[r.Site]
		switch {
		case exists && p.matches(have, want):
			continue
		case exists:
			// Replace the object in place, keeping its position.
			code, body, err := p.do(ctx, http.MethodPatch, "/id/"+want.ID, want)
			if err == nil && code != http.StatusOK {
				err = fmt.Errorf("caddy: updating %s: HTTP %d: %s", want.ID, code, snippet(body))
			}
			errs = append(errs, err)
		default:
			// Insert at the start of the server's routes so a catch-all route of another
			// application cannot shadow it. PUT on an array index inserts.
			code, body, err := p.do(ctx, http.MethodPut, p.routesPath()+"/0", want)
			if err == nil && code != http.StatusOK {
				// The server may have no routes array yet: create it (PUT fails if it exists).
				code, body, err = p.do(ctx, http.MethodPut, p.routesPath(), []route{want})
			}
			if err == nil && code != http.StatusOK {
				err = fmt.Errorf("caddy: adding %s: HTTP %d: %s", want.ID, code, snippet(body))
			}
			errs = append(errs, err)
		}
	}
	for site := range certs {
		if withCert[site] {
			continue
		}
		code, _, err := p.do(ctx, http.MethodDelete, "/id/"+proxy.CertID(site), nil)
		if err == nil && code != http.StatusOK && code != http.StatusNotFound {
			err = fmt.Errorf("caddy: removing the certificate of %s: HTTP %d", site, code)
		}
		errs = append(errs, err)
	}
	for site := range current {
		if wanted[site] {
			continue
		}
		code, body, err := p.do(ctx, http.MethodDelete, "/id/"+proxy.RoutePrefix+site, nil)
		if err == nil && code != http.StatusOK && code != http.StatusNotFound {
			err = fmt.Errorf("caddy: removing route of %s: HTTP %d: %s", site, code, snippet(body))
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// Inspect checks that the site's route exists with the right hosts and upstream.
func (p *Provider) Inspect(ctx context.Context, r proxy.Route) (bool, error) {
	if _, err := p.formsTarget(); err != nil {
		return false, err
	}
	code, body, err := p.do(ctx, http.MethodGet, "/id/"+r.ID(), nil)
	if err != nil {
		return false, err
	}
	if code == http.StatusNotFound {
		return false, nil
	}
	if code != http.StatusOK {
		return false, fmt.Errorf("caddy: reading %s: HTTP %d", r.ID(), code)
	}
	var have route
	if err := json.Unmarshal(body, &have); err != nil {
		return false, err
	}
	return p.matches(have, p.build(r)), nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}
