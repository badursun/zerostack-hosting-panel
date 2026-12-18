package cloudflare

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// What a check can say about one permission of a token.
const (
	PermissionOK       = "ok"
	PermissionMissing  = "missing"
	PermissionReadable = "readable" // it can be read; whether it can be changed shows only on use
	PermissionUnknown  = "unknown"  // Cloudflare's answer said neither
)

// PermissionCheck is the outcome for one permission.
type PermissionCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"` // code, when unknown
}

type permissionProbe struct {
	name string
	run  func(c *Client, ctx context.Context, token string, z Zone) string
}

// Cloudflare does not tell a token what it may do, so each permission is tried on one zone without
// changing anything: reading where reading is enough, and for the others a write request that lacks
// what it must have. Cloudflare refuses that one either way; as forbidden when the permission is
// missing, as invalid when it is there.
var permissionProbes = []permissionProbe{
	{"ssl_read", func(c *Client, ctx context.Context, token string, z Zone) string {
		return readable(c.probe(ctx, http.MethodGet, zonePath(z, "/settings/ssl"), nil, nil, token), PermissionOK)
	}},
	{"dns_write", func(c *Client, ctx context.Context, token string, z Zone) string {
		return writable(c.probe(ctx, http.MethodPost, zonePath(z, "/dns_records"), nil, struct{}{}, token))
	}},
	{"cache_purge", func(c *Client, ctx context.Context, token string, z Zone) string {
		return writable(c.probe(ctx, http.MethodPost, zonePath(z, "/purge_cache"), nil, struct{}{}, token))
	}},
	{"ssl_edit", func(c *Client, ctx context.Context, token string, z Zone) string {
		// The list comes first: without a signing request the second one may be found invalid
		// before anybody looks at the permission.
		if st := readable(c.probe(ctx, http.MethodGet, "/certificates", url.Values{"zone_id": {z.ID}}, nil, token), PermissionOK); st != PermissionOK {
			return st
		}
		return writable(c.probe(ctx, http.MethodPost, "/certificates", nil, map[string]any{"hostnames": []string{z.Name}}, token))
	}},
	{"config_edit", func(c *Client, ctx context.Context, token string, z Zone) string {
		return writable(c.probe(ctx, http.MethodPost, zonePath(z, "/rulesets"), nil, struct{}{}, token))
	}},
	{"bot_edit", func(c *Client, ctx context.Context, token string, z Zone) string {
		// There is no write that is sure to be refused, and a real one would change the whole zone.
		return readable(c.probe(ctx, http.MethodGet, zonePath(z, "/bot_management"), nil, nil, token), PermissionReadable)
	}},
}

func zonePath(z Zone, rest string) string { return "/zones/" + url.PathEscape(z.ID) + rest }

func (c *Client) probe(ctx context.Context, method, path string, q url.Values, body any, token string) error {
	_, err := c.do(ctx, method, path, q, body, token, "probe", nil)
	return err
}

func readable(err error, granted string) string {
	if err == nil {
		return granted
	}
	if refused(err) {
		return PermissionMissing
	}
	return CodeOf(err)
}

func writable(err error) string {
	if refused(err) {
		return PermissionMissing
	}
	if ce, ok := err.(*Error); ok && ce.Code == CodeAPI {
		if st := ce.Params["status"]; st == http.StatusBadRequest || st == http.StatusUnprocessableEntity {
			return PermissionOK
		}
	}
	if err == nil {
		return PermissionUnknown // not refused: it did not do what the probe relies on
	}
	return CodeOf(err)
}

// refused: the token itself is known to work here, so being turned away means this permission.
// Cloudflare also sends its authentication error (10000) with other statuses than 403.
func refused(err error) bool {
	ce, ok := err.(*Error)
	return ok && (ce.Code == CodeMissingPermission || ce.Code == CodeTokenInvalid ||
		ce.Code == CodeAPI && strings.Contains(ce.Detail, "10000 Authentication error"))
}

// CheckPermissions tries what the token may do in zone z. It changes nothing at Cloudflare.
func (c *Client) CheckPermissions(ctx context.Context, token string, z Zone) []PermissionCheck {
	out := make([]PermissionCheck, len(permissionProbes))
	var wg sync.WaitGroup
	for i, p := range permissionProbes {
		wg.Go(func() {
			st := p.run(c, ctx, token, z)
			out[i] = PermissionCheck{Name: p.name, Status: st}
			switch st {
			case PermissionOK, PermissionMissing, PermissionReadable, PermissionUnknown:
			default: // an error code
				out[i].Status, out[i].Error = PermissionUnknown, st
			}
		})
	}
	wg.Wait()
	return out
}

// UncheckedPermissions is the answer when there is no zone to try them on.
func UncheckedPermissions() []PermissionCheck {
	out := make([]PermissionCheck, len(permissionProbes))
	for i, p := range permissionProbes {
		out[i] = PermissionCheck{Name: p.name, Status: PermissionUnknown}
	}
	return out
}
