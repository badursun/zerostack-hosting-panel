package cloudflare

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// TurnstileWidget is one Turnstile widget returned by the account API. Secret is only
// returned by Create, Get, Update and RotateSecret; List omits it.
type TurnstileWidget struct {
	Sitekey string   `json:"sitekey"`
	Secret  string   `json:"secret,omitempty"`
	Name    string   `json:"name"`
	Mode    string   `json:"mode"`
	Domains []string `json:"domains"`
}

const turnstilePermission = "turnstile_edit"

func turnstilePath(accountID string) string {
	return "/accounts/" + url.PathEscape(accountID) + "/challenges/widgets"
}

// ListTurnstileWidgets returns every widget of an account (bounded to 100 pages of 100).
func (c *Client) ListTurnstileWidgets(ctx context.Context, token, accountID string) ([]TurnstileWidget, error) {
	out := []TurnstileWidget{}
	for page := 1; page <= 100; page++ {
		q := url.Values{"page": {strconv.Itoa(page)}, "per_page": {"100"}}
		var widgets []TurnstileWidget
		info, err := c.do(ctx, http.MethodGet, turnstilePath(accountID), q, nil, token, turnstilePermission, &widgets)
		if err != nil {
			return nil, err
		}
		out = append(out, widgets...)
		if info == nil || info.TotalPages <= page || len(widgets) == 0 {
			break
		}
	}
	return out, nil
}

// CreateTurnstileWidget creates a managed-mode widget with the given name and domains.
func (c *Client) CreateTurnstileWidget(ctx context.Context, token, accountID, name string, domains []string) (TurnstileWidget, error) {
	var out TurnstileWidget
	body := map[string]any{"name": name, "domains": domains, "mode": "managed"}
	_, err := c.do(ctx, http.MethodPost, turnstilePath(accountID), nil, body, token, turnstilePermission, &out)
	return out, err
}

// GetTurnstileWidget returns one widget, including its secret.
func (c *Client) GetTurnstileWidget(ctx context.Context, token, accountID, sitekey string) (TurnstileWidget, error) {
	var out TurnstileWidget
	_, err := c.do(ctx, http.MethodGet, turnstilePath(accountID)+"/"+url.PathEscape(sitekey), nil, nil, token, turnstilePermission, &out)
	return out, err
}

// UpdateTurnstileWidget replaces the name and complete domain list of a widget.
func (c *Client) UpdateTurnstileWidget(ctx context.Context, token, accountID, sitekey, name string, domains []string) (TurnstileWidget, error) {
	var out TurnstileWidget
	body := map[string]any{"name": name, "domains": domains, "mode": "managed"}
	_, err := c.do(ctx, http.MethodPut, turnstilePath(accountID)+"/"+url.PathEscape(sitekey), nil, body, token, turnstilePermission, &out)
	return out, err
}

// DeleteTurnstileWidget removes a widget.
func (c *Client) DeleteTurnstileWidget(ctx context.Context, token, accountID, sitekey string) error {
	_, err := c.do(ctx, http.MethodDelete, turnstilePath(accountID)+"/"+url.PathEscape(sitekey), nil, nil, token, turnstilePermission, nil)
	return err
}

// RotateTurnstileSecret makes a new secret for a widget and returns the widget with it. The old
// secret stops working immediately; this is only a fallback for adopting a widget whose Get answer
// did not include the secret.
func (c *Client) RotateTurnstileSecret(ctx context.Context, token, accountID, sitekey string) (TurnstileWidget, error) {
	var out TurnstileWidget
	body := map[string]any{"invalidate_immediately": true}
	_, err := c.do(ctx, http.MethodPost, turnstilePath(accountID)+"/"+url.PathEscape(sitekey)+"/rotate_secret", nil, body, token, turnstilePermission, &out)
	return out, err
}

// CheckTurnstilePermission reports whether the token may edit Turnstile widgets of the
// account. It reads the list and then sends an empty create body, which Cloudflare refuses
// as invalid before creating anything; a token without the permission is refused first.
func (c *Client) CheckTurnstilePermission(ctx context.Context, token, accountID string) PermissionCheck {
	check := PermissionCheck{Name: turnstilePermission, Status: PermissionUnknown}
	if accountID == "" {
		return check
	}
	path := turnstilePath(accountID)
	st := readable(c.probe(ctx, http.MethodGet, path, url.Values{"per_page": {"5"}}, nil, token), PermissionOK)
	if st != PermissionOK {
		check.Status, check.Error = normalizeProbeStatus(st)
		return check
	}
	st = writable(c.probe(ctx, http.MethodPost, path, nil, map[string]any{}, token))
	check.Status, check.Error = normalizeProbeStatus(st)
	return check
}

func normalizeProbeStatus(st string) (string, string) {
	switch st {
	case PermissionOK, PermissionMissing, PermissionReadable, PermissionUnknown:
		return st, ""
	default:
		return PermissionUnknown, st
	}
}
