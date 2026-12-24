package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client is a minimal Cloudflare API v4 client. baseURL is fixed in production; tests pass
// an httptest URL and client to NewClient.
type Client struct {
	baseURL string
	http    *http.Client
}

// NewClient creates a client. An empty baseURL or nil http client uses the production values
// (api.cloudflare.com, 10s timeout, redirects refused).
func NewClient(baseURL string, hc *http.Client) *Client {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	} else {
		copied := *hc
		hc = &copied
	}
	if hc.Timeout == 0 {
		hc.Timeout = 10 * time.Second
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), http: hc}
}

type apiPageInfo struct {
	Page       int `json:"page"`
	TotalPages int `json:"total_pages"`
	Cursors    struct {
		After string `json:"after"`
	} `json:"cursors"`
}

type apiEnvelope struct {
	Success    bool            `json:"success"`
	Errors     []apiErrorItem  `json:"errors"`
	Result     json.RawMessage `json:"result"`
	ResultInfo *apiPageInfo    `json:"result_info"`
}

type apiErrorItem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func classify(status int, env *apiEnvelope, header http.Header, token, permission, detail string) *Error {
	msgs := []string{}
	if env != nil {
		for _, e := range env.Errors {
			msgs = append(msgs, fmt.Sprintf("%d %s", e.Code, e.Message))
		}
	}
	if detail == "" {
		detail = strings.Join(msgs, "; ")
	}
	detail = SanitizeError(detail, token)
	lower := strings.ToLower(detail)
	reason := &Error{Detail: detail}
	switch {
	case status == http.StatusTooManyRequests:
		reason.Code = CodeRateLimited
		reason.Params = map[string]any{"retry_after": retryAfterSeconds(header.Get("Retry-After"))}
	case status == http.StatusUnauthorized:
		reason.Code = CodeTokenInvalid
	case status == http.StatusForbidden:
		switch {
		case strings.Contains(lower, "invalid access token") || strings.Contains(lower, "9109"):
			reason.Code = CodeTokenInvalid
		case strings.Contains(lower, "plan") || strings.Contains(lower, "entitlement") || strings.Contains(lower, "not available"):
			reason.Code = CodePlanUnsupported
		case permission == "":
			reason.Code = CodeTokenInvalid
		default:
			reason.Code = CodeMissingPermission
			reason.Params = map[string]any{"permission": permission}
		}
	case status == http.StatusNotFound:
		reason.Code = CodeZoneMissing
	default:
		reason.Code = CodeAPI
		reason.Params = map[string]any{"status": status}
	}
	return reason
}

func networkError(ctx context.Context, err error, token string) *Error {
	detail := SanitizeError(err.Error(), token)
	var ne net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout() {
		return &Error{Code: CodeTimeout, Detail: detail}
	}
	return &Error{Code: CodeAPI, Detail: detail}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, token, permission string, out any) (*apiPageInfo, error) {
	u := c.baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, &Error{Code: CodeAPI, Detail: "encode request"}
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, &Error{Code: CodeAPI, Detail: SanitizeError(err.Error(), token)}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "ZeroStack")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, networkError(ctx, err, token)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil {
		return nil, networkError(ctx, err, token)
	}
	var env apiEnvelope
	_ = json.Unmarshal(raw, &env)
	if res.StatusCode < 200 || res.StatusCode >= 300 || !env.Success {
		status := res.StatusCode
		if status >= 200 && status < 300 {
			status = http.StatusBadRequest // success:false with 200 still an API refusal
			if len(env.Errors) == 0 {
				return nil, &Error{Code: CodeAPI, Detail: "API reported success=false"}
			}
		}
		return nil, classify(status, &env, res.Header, token, permission, "")
	}
	if out != nil && len(env.Result) > 0 && string(env.Result) != "null" {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return nil, &Error{Code: CodeAPI, Detail: "unexpected response shape"}
		}
	}
	if env.ResultInfo != nil {
		return env.ResultInfo, nil
	}
	return nil, nil
}

// VerifyToken checks a token with /user/tokens/verify. A token that is not active returns
// cloudflare.token_inactive; an invalid one cloudflare.token_invalid.
func (c *Client) VerifyToken(ctx context.Context, token string) (TokenInfo, error) {
	var info TokenInfo
	_, err := c.do(ctx, http.MethodGet, "/user/tokens/verify", nil, nil, token, "", &info)
	if err != nil {
		var ce *Error
		if errors.As(err, &ce) && (ce.Code == CodeMissingPermission || ce.Code == CodeAPI && ce.Params["status"] == http.StatusBadRequest) {
			return info, &Error{Code: CodeTokenInvalid, Detail: ce.Detail}
		}
		return info, err
	}
	if info.Status != "active" {
		return info, &Error{Code: CodeTokenInactive, Params: map[string]any{"status": info.Status}}
	}
	return info, nil
}

// zonePageWorkers is how many zone pages are asked for at the same time after the first.
const zonePageWorkers = 4

// ListZones returns every zone the token can read (50 per page, bounded to 100 pages). The first
// page says how many there are; the rest are asked for a few at a time, so a long list takes about
// as long as a few pages, not as all of them in a row.
func (c *Client) ListZones(ctx context.Context, token string) ([]Zone, error) {
	page := func(ctx context.Context, n int) ([]Zone, *apiPageInfo, error) {
		q := url.Values{"per_page": {"50"}, "page": {strconv.Itoa(n)}}
		var zones []Zone
		info, err := c.do(ctx, http.MethodGet, "/zones", q, nil, token, "zone_read", &zones)
		return zones, info, err
	}
	first, info, err := page(ctx, 1)
	if err != nil {
		return nil, err
	}
	out := append([]Zone{}, first...)
	if info == nil || len(first) == 0 || info.TotalPages <= 1 {
		return out, nil
	}
	pages := min(info.TotalPages, 100)
	rest := make([][]Zone, pages+1)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		failure error
	)
	next := make(chan int)
	for range min(zonePageWorkers, pages-1) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range next {
				zones, _, err := page(ctx, n)
				if err != nil {
					mu.Lock()
					if failure == nil {
						failure = err
						cancel()
					}
					mu.Unlock()
					continue
				}
				rest[n] = zones
			}
		}()
	}
feed:
	for n := 2; n <= pages; n++ {
		select {
		case next <- n:
		case <-ctx.Done():
			break feed
		}
	}
	close(next)
	wg.Wait()
	if failure != nil {
		return nil, failure
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	for _, zones := range rest[2:] {
		out = append(out, zones...)
	}
	return out, nil
}

// ZoneSSLMode returns the zone's SSL/TLS encryption mode (flexible, full, strict, off).
func (c *Client) ZoneSSLMode(ctx context.Context, token, zoneID string) (string, error) {
	var res struct {
		Value string `json:"value"`
	}
	_, err := c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/settings/ssl", nil, nil, token, "ssl_read", &res)
	if err != nil {
		return "", err
	}
	return strings.ToLower(res.Value), nil
}

// DNSProxied reports whether the exact hostname exists in the zone's DNS records and whether
// any of its address records is proxied. found=false means no record matched.
func (c *Client) DNSProxied(ctx context.Context, token, zoneID, host string) (proxied, found bool, err error) {
	q := url.Values{"name": {host}, "per_page": {"100"}}
	var records []struct {
		Type    string `json:"type"`
		Name    string `json:"name"`
		Proxied bool   `json:"proxied"`
	}
	_, err = c.do(ctx, http.MethodGet, "/zones/"+url.PathEscape(zoneID)+"/dns_records", q, nil, token, "dns_read", &records)
	if err != nil {
		return false, false, err
	}
	for _, r := range records {
		if !strings.EqualFold(r.Name, host) {
			continue
		}
		switch strings.ToUpper(r.Type) {
		case "A", "AAAA", "CNAME":
			found = true
			if r.Proxied {
				proxied = true
			}
		}
	}
	return proxied, found, nil
}

// PurgeHosts purges the cache for exactly these hostnames (no zone-wide purge, ever). Hosts
// are validated, deduplicated and sent in chunks of at most 100, the API maximum per request.
func (c *Client) PurgeHosts(ctx context.Context, token, zoneID string, hosts []string) error {
	clean := make([]string, 0, len(hosts))
	seen := map[string]bool{}
	for _, h := range hosts {
		nh, ok := NormalizeHost(h)
		if !ok {
			return &Error{Code: CodeInvalidHost, Detail: SanitizeError("invalid host "+h, token)}
		}
		if !seen[nh] {
			seen[nh] = true
			clean = append(clean, nh)
		}
	}
	if len(clean) == 0 {
		return &Error{Code: CodeInvalidHost, Detail: "no hosts to purge"}
	}
	for start := 0; start < len(clean); start += 100 {
		end := min(start+100, len(clean))
		body := map[string]any{"hosts": clean[start:end]}
		if _, err := c.do(ctx, http.MethodPost, "/zones/"+url.PathEscape(zoneID)+"/purge_cache", nil, body, token, "cache_purge", nil); err != nil {
			return err
		}
	}
	return nil
}
