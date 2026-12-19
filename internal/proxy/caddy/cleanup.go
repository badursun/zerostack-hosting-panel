package caddy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/proxy"
)

// PlanCleanup lists ZeroStack's route and certificate IDs from the configured Caddy server
// and TLS app. Nothing is changed and no certificate or key is printed.
func (p *Provider) PlanCleanup(ctx context.Context) ([]proxy.CleanupItem, error) {
	items := []proxy.CleanupItem{}
	seen := map[string]bool{}
	code, body, err := p.do(ctx, http.MethodGet, p.routesPath(), nil)
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound || (code == http.StatusOK && strings.TrimSpace(string(body)) == "null") {
		// No routes in this server yet.
	} else if code != http.StatusOK {
		return nil, fmt.Errorf("caddy: reading routes of server %q: HTTP %d", p.Server, code)
	} else {
		var all []route
		if err := json.Unmarshal(body, &all); err != nil {
			return nil, errors.New("caddy: unexpected routes JSON")
		}
		for _, r := range all {
			if r.ID == "" || seen[r.ID] {
				continue
			}
			if r.ID != proxy.PanelRouteID && proxy.SiteOf(r.ID) == "" {
				continue
			}
			seen[r.ID] = true
			items = append(items, proxy.CleanupItem{
				ID:        r.ID,
				Kind:      "route",
				Removable: true,
				Panel:     r.ID == proxy.PanelRouteID,
			})
		}
	}
	code, body, err = p.do(ctx, http.MethodGet, pemPath, nil)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK || strings.TrimSpace(string(body)) == "null" {
		if code == http.StatusOK || code == http.StatusNotFound || code == http.StatusBadRequest {
			return items, nil
		}
		return nil, fmt.Errorf("caddy: reading certificates: HTTP %d", code)
	}
	var certs []struct {
		ID string `json:"@id"`
	}
	if err := json.Unmarshal(body, &certs); err != nil {
		// Never include the body: it holds private keys.
		return nil, errors.New("caddy: unexpected certificates JSON")
	}
	for _, c := range certs {
		if c.ID == "" || seen[c.ID] || proxy.SiteOfCert(c.ID) == "" {
			continue
		}
		seen[c.ID] = true
		items = append(items, proxy.CleanupItem{ID: c.ID, Kind: "certificate", Removable: true})
	}
	return items, nil
}

// RemoveCleanup deletes only the given ZeroStack route and certificate IDs through
// Caddy's /id/<id> endpoint. The array position does not matter, and a 404 (already gone)
// is not an error, so running it again after an interruption is safe.
func (p *Provider) RemoveCleanup(ctx context.Context, items []proxy.CleanupItem) ([]string, error) {
	removed := []string{}
	var errs []error
	for _, item := range items {
		if !item.Removable {
			continue
		}
		valid := false
		switch item.Kind {
		case "route", "":
			valid = item.ID == proxy.PanelRouteID || proxy.SiteOf(item.ID) != ""
		case "certificate":
			valid = proxy.SiteOfCert(item.ID) != ""
		}
		if !valid {
			errs = append(errs, fmt.Errorf("%s: not a ZeroStack %s id", item.ID, item.Kind))
			continue
		}
		code, _, err := p.do(ctx, http.MethodDelete, "/id/"+url.PathEscape(item.ID), nil)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", item.ID, err))
			continue
		}
		switch code {
		case http.StatusOK:
			removed = append(removed, item.ID)
		case http.StatusNotFound:
			// Already gone (for example an earlier run was interrupted).
		default:
			errs = append(errs, fmt.Errorf("%s: HTTP %d", item.ID, code))
		}
	}
	return removed, errors.Join(errs...)
}
