package cloudflare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeCF struct {
	t       *testing.T
	mu      sync.Mutex
	reqs    []recordedReq
	handler func(w http.ResponseWriter, r *http.Request, body map[string]any)
}

type recordedReq struct {
	Method string
	Path   string
	Query  string
	Auth   string
	Body   map[string]any
}

func (f *fakeCF) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw := []byte{}
	if r.Body != nil {
		buf := make([]byte, 1<<20)
		n, _ := r.Body.Read(buf)
		raw = buf[:n]
	}
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	f.mu.Lock()
	f.reqs = append(f.reqs, recordedReq{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), body})
	h := f.handler
	f.mu.Unlock()
	if h != nil {
		h(w, r, body)
		return
	}
	writeCF(w, http.StatusOK, true, nil, map[string]any{})
}

func (f *fakeCF) requests() []recordedReq {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedReq(nil), f.reqs...)
}

func writeCF(w http.ResponseWriter, status int, success bool, errs []map[string]any, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	res := map[string]any{"success": success, "errors": errs, "messages": []any{}, "result": result}
	if result == nil {
		res["result"] = nil
	}
	_ = json.NewEncoder(w).Encode(res)
}

func newClientFor(t *testing.T, h http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewClient(srv.URL, srv.Client()), srv
}

func TestMatchZoneAndNormalizeHost(t *testing.T) {
	zones := []Zone{{ID: "z1", Name: "example.com"}, {ID: "z2", Name: "sub.example.com"}, {ID: "z3", Name: "other.org"}}
	if z, ok := MatchZone("www.sub.example.com", zones); !ok || z.ID != "z2" {
		t.Fatalf("longest suffix: %+v %v", z, ok)
	}
	if z, ok := MatchZone("a.example.com", zones); !ok || z.ID != "z1" {
		t.Fatalf("zone apex: %+v %v", z, ok)
	}
	if _, ok := MatchZone("notexample.com", zones); ok {
		t.Fatal("suffix without dot matched")
	}
	if _, ok := MatchZone("example.com.evil.net", zones); ok {
		t.Fatal("other domain matched")
	}
	if z, ok := MatchZone("EXAMPLE.COM.", zones); !ok || z.ID != "z1" {
		t.Fatalf("case/trailing dot: %+v %v", z, ok)
	}
	for in, ok := range map[string]bool{"Example.COM": true, "www.example.com": true, "a-b.example.com": true,
		"http://example.com": false, "example.com/path": false, "a_b.example.com": false, "-a.com": false, "": false} {
		got, valid := NormalizeHost(in)
		if valid != ok {
			t.Errorf("NormalizeHost(%q) = %q,%v want %v", in, got, valid, ok)
		}
	}
}

func TestVerifyTokenAndClassification(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		success    bool
		errs       []map[string]any
		result     any
		wantCode   string
		wantStatus string
	}{
		{"active", 200, true, nil, map[string]any{"id": "tok1", "status": "active", "expires_on": "2027-01-01T00:00:00Z"}, "", "active"},
		{"disabled", 200, true, nil, map[string]any{"id": "tok1", "status": "disabled"}, CodeTokenInactive, ""},
		{"invalid 401", 401, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil, CodeTokenInvalid, ""},
		{"invalid success false", 200, false, []map[string]any{{"code": 1000, "message": "Invalid API Token"}}, nil, CodeTokenInvalid, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/user/tokens/verify" || r.Header.Get("Authorization") != "Bearer secret-token-123" {
					w.WriteHeader(500)
					return
				}
				writeCF(w, tc.status, tc.success, tc.errs, tc.result)
			}))
			defer srv.Close()
			c := NewClient(srv.URL, srv.Client())
			info, err := c.VerifyToken(context.Background(), "secret-token-123")
			if tc.wantCode == "" {
				if err != nil || info.Status != tc.wantStatus || info.ID != "tok1" {
					t.Fatalf("info=%+v err=%v", info, err)
				}
				return
			}
			if CodeOf(err) != tc.wantCode {
				t.Fatalf("err=%v code=%q want %q", err, CodeOf(err), tc.wantCode)
			}
		})
	}
}

func TestListZonesPaginationAndPermissions(t *testing.T) {
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		if r.URL.Path != "/zones" {
			writeCF(w, 404, false, []map[string]any{{"code": 7003, "message": "no route"}}, nil)
			return
		}
		page := r.URL.Query().Get("page")
		if r.URL.Query().Get("per_page") != "50" {
			t.Errorf("per_page=%s", r.URL.Query().Get("per_page"))
		}
		var out []Zone
		if page == "1" {
			out = []Zone{{ID: "z1", Name: "a.example.com"}}
		} else {
			out = []Zone{{ID: "z2", Name: "b.example.com"}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": out,
			"result_info": map[string]any{"page": map[string]int{"1": 1, "2": 2}[page], "total_pages": 2}})
	}
	c, _ := newClientFor(t, f)
	zones, err := c.ListZones(context.Background(), "tok")
	if err != nil || len(zones) != 2 || zones[1].ID != "z2" {
		t.Fatalf("zones=%+v err=%v", zones, err)
	}
	// Missing permission vs rate limit vs zone gone vs plan restriction.
	errs := []struct {
		status int
		header map[string]string
		errs   []map[string]any
		code   string
		param  string
	}{
		{403, nil, []map[string]any{{"code": 10000, "message": "Authentication error: token lacks Zone Read"}}, CodeMissingPermission, "zone_read"},
		{403, nil, []map[string]any{{"code": 10000, "message": "Hostname purge is not available on your plan"}}, CodePlanUnsupported, ""},
		{403, nil, []map[string]any{{"code": 9109, "message": "Invalid access token"}}, CodeTokenInvalid, ""},
		{429, map[string]string{"Retry-After": "17"}, []map[string]any{{"code": 10000, "message": "rate limited"}}, CodeRateLimited, ""},
		{404, nil, []map[string]any{{"code": 7003, "message": "Could not route"}}, CodeZoneMissing, ""},
		{500, nil, []map[string]any{{"code": 10000, "message": "internal"}}, CodeAPI, ""},
	}
	for _, tc := range errs {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for k, v := range tc.header {
				w.Header().Set(k, v)
			}
			writeCF(w, tc.status, false, tc.errs, nil)
		}))
		c := NewClient(srv.URL, srv.Client())
		_, err := c.ListZones(context.Background(), "secret-token-xyz")
		srv.Close()
		var ce *Error
		if CodeOf(err) != tc.code {
			t.Fatalf("status %d: got %v want %s", tc.status, err, tc.code)
		}
		if !asError(err, &ce) {
			t.Fatalf("not a *Error: %T", err)
		}
		if tc.param != "" && ce.Params["permission"] != tc.param {
			t.Fatalf("params: %+v", ce)
		}
		if tc.code == CodeRateLimited {
			if ce.Params["retry_after"] != float64(17) && ce.Params["retry_after"] != 17 {
				t.Fatalf("retry_after: %+v", ce.Params)
			}
		}
		if strings.Contains(err.Error(), "secret-token-xyz") {
			t.Fatalf("token in error: %v", err)
		}
	}
}

func asError(err error, target **Error) bool {
	if ce, ok := err.(*Error); ok {
		*target = ce
		return true
	}
	return false
}

func TestStatusCallsAndPurgeOnlyHosts(t *testing.T) {
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/settings/ssl":
			writeCF(w, 200, true, nil, map[string]any{"id": "ssl", "value": "flexible"})
		case r.Method == http.MethodGet && r.URL.Path == "/zones/z1/dns_records":
			writeCF(w, 200, true, nil, []map[string]any{
				{"type": "A", "name": "a.example.com", "proxied": true},
				{"type": "TXT", "name": "a.example.com", "proxied": false},
				{"type": "A", "name": "other.example.com", "proxied": false},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/zones/z1/purge_cache":
			writeCF(w, 200, true, nil, map[string]any{"id": "purge1"})
		default:
			writeCF(w, 404, false, []map[string]any{{"code": 7003, "message": "not found"}}, nil)
		}
	}
	c, _ := newClientFor(t, f)
	ctx := context.Background()
	mode, err := c.ZoneSSLMode(ctx, "tok", "z1")
	if err != nil || mode != "flexible" {
		t.Fatalf("ssl: %q %v", mode, err)
	}
	proxied, found, err := c.DNSProxied(ctx, "tok", "z1", "a.example.com")
	if err != nil || !found || !proxied {
		t.Fatalf("dns: %v %v %v", proxied, found, err)
	}
	proxied, found, err = c.DNSProxied(ctx, "tok", "z1", "unlisted.example.com")
	if err != nil || found || proxied {
		t.Fatalf("dns missing: %v %v %v", proxied, found, err)
	}
	if err := c.PurgeHosts(ctx, "tok", "z1", []string{"A.example.com.", "a.example.com", "www.example.com"}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	var purge recordedReq
	for _, r := range reqs {
		if strings.HasSuffix(r.Path, "/purge_cache") {
			purge = r
		}
	}
	if purge.Method != http.MethodPost || purge.Auth != "Bearer tok" {
		t.Fatalf("purge request: %+v", purge)
	}
	hosts, _ := purge.Body["hosts"].([]any)
	if len(hosts) != 2 || hosts[0] != "a.example.com" || hosts[1] != "www.example.com" {
		t.Fatalf("purge hosts: %+v", purge.Body)
	}
	if _, has := purge.Body["purge_everything"]; has {
		t.Fatalf("purge_everything sent: %+v", purge.Body)
	}
	if len(purge.Body) != 1 {
		t.Fatalf("extra purge fields: %+v", purge.Body)
	}
	if err := c.PurgeHosts(ctx, "tok", "z1", []string{"http://evil.example.com"}); CodeOf(err) != CodeInvalidHost {
		t.Fatalf("invalid host: %v", err)
	}
}

func TestPurgeChunksAt100(t *testing.T) {
	f := &fakeCF{t: t}
	f.handler = func(w http.ResponseWriter, r *http.Request, _ map[string]any) {
		writeCF(w, 200, true, nil, map[string]any{"id": "p"})
	}
	c, _ := newClientFor(t, f)
	hosts := make([]string, 205)
	for i := range hosts {
		hosts[i] = fmt.Sprintf("h%d.example.com", i)
	}
	if err := c.PurgeHosts(context.Background(), "tok", "z1", hosts); err != nil {
		t.Fatal(err)
	}
	var calls []recordedReq
	for _, r := range f.requests() {
		if strings.HasSuffix(r.Path, "/purge_cache") {
			calls = append(calls, r)
		}
	}
	if len(calls) != 3 {
		t.Fatalf("chunk calls: %d", len(calls))
	}
	for i, want := range []int{100, 100, 5} {
		got, _ := calls[i].Body["hosts"].([]any)
		if len(got) != want {
			t.Fatalf("chunk %d: %d hosts want %d", i, len(got), want)
		}
	}
}

func TestRedirectDoesNotCarryTokenToAnotherHost(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeCF(w, 200, true, nil, []any{})
	}))
	defer other.Close()
	main := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/zones", http.StatusTemporaryRedirect)
	}))
	defer main.Close()
	c := NewClient(main.URL, main.Client())
	_, err := c.ListZones(context.Background(), "very-secret-token")
	if err == nil || hits.Load() != 0 {
		t.Fatalf("redirect followed: err=%v hits=%d", err, hits.Load())
	}
	if strings.Contains(err.Error(), "very-secret-token") {
		t.Fatalf("token in error: %v", err)
	}
}

func TestTimeoutAndSanitization(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer srv.Close()
	defer close(release)
	c := NewClient(srv.URL, nil)
	c.http.Timeout = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := c.ListZones(ctx, "secret-token-abc")
	if CodeOf(err) != CodeTimeout || time.Since(start) > 2*time.Second {
		t.Fatalf("timeout: %v after %v", err, time.Since(start))
	}
	if got := SanitizeError("request failed: Authorization: Bearer secret-token-abc token=secret-token-abc", "secret-token-abc"); strings.Contains(got, "secret-token-abc") {
		t.Fatalf("sanitize: %q", got)
	}
	// An API error message that echoes the token is sanitized in Detail too.
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeCF(w, 403, false, []map[string]any{{"code": 10000, "message": "bad token secret-token-abc"}}, nil)
	}))
	defer echo.Close()
	c2 := NewClient(echo.URL, echo.Client())
	_, err = c2.ListZones(context.Background(), "secret-token-abc")
	if err == nil || strings.Contains(err.Error(), "secret-token-abc") {
		t.Fatalf("echoed token leaked: %v", err)
	}
}

// A slow API with many zone pages: after the first page the rest are asked for a few at a time, the
// zones come back in page order, and one failed page fails the whole list.
func TestListZonesAsksForPagesTogether(t *testing.T) {
	const pages, delay = 9, 80 * time.Millisecond
	var inFlight, most atomic.Int32
	failPage := ""
	_, srv := newClientFor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		time.Sleep(delay)
		page := r.URL.Query().Get("page")
		if page == failPage {
			writeCF(w, 500, false, []map[string]any{{"code": 10000, "message": "internal"}}, nil)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "errors": []any{}, "result": []Zone{{ID: "z" + page, Name: page + ".example.com"}},
			"result_info": map[string]any{"total_pages": pages}})
	}))
	c := NewClient(srv.URL, srv.Client())
	start := time.Now()
	zones, err := c.ListZones(context.Background(), "tok")
	took := time.Since(start)
	if err != nil || len(zones) != pages {
		t.Fatalf("zones=%d err=%v", len(zones), err)
	}
	for i, z := range zones {
		if z.ID != fmt.Sprintf("z%d", i+1) {
			t.Fatalf("zone %d = %s, want page order", i, z.ID)
		}
	}
	if m := most.Load(); m < 2 || m > zonePageWorkers {
		t.Fatalf("pages asked for at once = %d, want 2..%d", m, zonePageWorkers)
	}
	// One page, then eight in two rounds of four; one after the other it would be nine.
	if took >= time.Duration(pages)*delay {
		t.Fatalf("listing took %v, as long as every page in a row", took)
	}
	failPage = "5"
	if _, err := c.ListZones(context.Background(), "tok"); CodeOf(err) != CodeAPI {
		t.Fatalf("failed page: err=%v code=%q", err, CodeOf(err))
	}
}
