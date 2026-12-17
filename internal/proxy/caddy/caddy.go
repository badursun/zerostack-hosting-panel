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
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// Provider talks to the Caddy Admin API.
type Provider struct {
	Admin    string // e.g. http://caddy:2019
	Server   string // HTTP server name in Caddy's config, e.g. srv0
	Upstream string // origin dial address, host:port
	Client   *http.Client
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
	if strings.Contains(upstream, "://") {
		upstream = strings.SplitN(upstream, "://", 2)[1]
	}
	upstream = strings.TrimSuffix(upstream, "/")
	if upstream == "" || !strings.Contains(upstream, ":") {
		return nil, fmt.Errorf("origin upstream must be host:port, got %q", upstream)
	}
	return &Provider{Admin: strings.TrimSuffix(admin, "/"), Server: server, Upstream: upstream,
		// Caddy closes admin connections when it reloads its configuration, which every change
		// does; a reused keep-alive connection would fail with EOF.
		Client: &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}}, nil
}

func (p *Provider) Name() string { return "caddy" }

type route struct {
	ID       string           `json:"@id,omitempty"`
	Match    []map[string]any `json:"match,omitempty"`
	Handle   []map[string]any `json:"handle,omitempty"`
	Terminal bool             `json:"terminal,omitempty"`
}

func (p *Provider) build(r proxy.Route) route {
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

func (p *Provider) matches(have route, want route) bool {
	if !proxy.SameDomains(hostsOf(have), hostsOf(want)) || len(have.Handle) != 1 {
		return false
	}
	raw, _ := json.Marshal(have.Handle[0]["upstreams"])
	return strings.Contains(string(raw), `"`+p.Upstream+`"`)
}

// Apply creates, updates and removes ZeroStack's routes only.
func (p *Provider) Apply(ctx context.Context, desired []proxy.Route) error {
	current, err := p.ourRoutes(ctx)
	if err != nil {
		return err
	}
	var errs []error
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
