package loadtest

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunCapsRefused(t *testing.T) {
	cand := []Candidate{{Path: "/index.html", ETag: `"a"`}}
	for _, opts := range []Options{
		{Upstream: "http://127.0.0.1:1", Host: "x.invalid", Requests: MaxRequests + 1, Concurrency: 1, MaxSeconds: 1},
		{Upstream: "http://127.0.0.1:1", Host: "x.invalid", Requests: 1, Concurrency: MaxConcurrency + 1, MaxSeconds: 1},
		{Upstream: "http://127.0.0.1:1", Host: "x.invalid", Requests: 1, Concurrency: 1, MaxSeconds: MaxSeconds + 1},
	} {
		if _, err := Run(context.Background(), opts, cand); err == nil {
			t.Fatalf("limits accepted: %+v", opts)
		}
	}
	if _, err := Run(context.Background(), Options{Upstream: "http://127.0.0.1:1", Host: "x.invalid", Requests: 1, Concurrency: 1, MaxSeconds: 1}, nil); err == nil {
		t.Fatal("empty candidates accepted")
	}
}

func TestRunTargetsOnlyUpstreamAndNeverResolvesSiteDomain(t *testing.T) {
	var requests, hostOK atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Host == "cannot-resolve.invalid" {
			hostOK.Add(1)
		}
		if r.Header.Get("Accept-Encoding") == "identity" {
			w.Header().Set("Content-Encoding", "")
		}
		if r.Header.Get("If-None-Match") == `"etag"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	cand := []Candidate{{Path: "/index.html", ETag: `"etag"`}}
	res, err := Run(context.Background(), Options{Upstream: srv.URL, Host: "cannot-resolve.invalid",
		Requests: 12, Concurrency: 3, MaxSeconds: 5}, cand)
	if err != nil {
		t.Fatal(err)
	}
	if res.Overall.Count != 12 || res.Cold.Count != 1 || res.Overall.Errors != 0 {
		t.Fatalf("result: %+v", res)
	}
	if int(hostOK.Load()) != int(requests.Load()) || requests.Load() != 12 {
		t.Fatalf("Host header not set on all requests: hostOK=%d requests=%d", hostOK.Load(), requests.Load())
	}
	if res.Conditional.Count == 0 || res.Conditional.Status304 == 0 {
		t.Fatalf("conditional row: %+v", res.Conditional)
	}
	if res.Warm.Count == 0 || res.Overall.BytesTransferred <= 0 {
		t.Fatalf("warm/bytes: %+v", res)
	}
	if !strings.Contains(res.Note, "not real users") {
		t.Fatalf("note: %q", res.Note)
	}
}

func TestAdminDropCacheAndMetrics(t *testing.T) {
	var dropped atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cache/drop":
			if r.Method == http.MethodPost {
				dropped.Add(1)
			}
			_, _ = w.Write([]byte(`{"dropped":true}`))
		case "/metrics":
			_, _ = w.Write([]byte(`{"cpu_seconds":1.5,"rss_bytes":4096}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	a := &Admin{BaseURL: srv.URL, Client: srv.Client()}
	if err := a.DropCache(context.Background()); err != nil || dropped.Load() != 1 {
		t.Fatalf("drop: %v %d", err, dropped.Load())
	}
	cpu, rss, err := a.ProcessStats(context.Background())
	if err != nil || cpu != 1.5 || rss != 4096 {
		t.Fatalf("metrics: %v %v %v", cpu, rss, err)
	}
}

func TestRunTimeoutDoesNotCountCutOffRequestsAsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(150 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	cand := []Candidate{{Path: "/index.html", ETag: `"a"`}}
	res, err := Run(context.Background(), Options{Upstream: srv.URL, Host: "x.invalid",
		Requests: 100, Concurrency: 4, MaxSeconds: 1}, cand)
	if err != nil {
		t.Fatal(err)
	}
	if !res.TimedOut {
		t.Fatalf("expected timeout: %+v", res)
	}
	if res.Overall.Errors != 0 || res.Overall.ErrorRate != 0 || res.Overall.StatusOther != 0 {
		t.Fatalf("cut-off requests counted as errors: %+v", res.Overall)
	}
}

func TestStatsGroupThroughputUsesGroupSpan(t *testing.T) {
	base := time.Now()
	slow := newAccumulator()
	slow.add(sample{group: "cold", status: 200, start: base, end: base.Add(time.Second)})
	if s := slow.stats(); s.ThroughputRPS != 1 {
		t.Fatalf("cold single-request throughput: %+v", s)
	}
	warm := newAccumulator()
	for i := range 10 {
		start := base.Add(time.Second)
		warm.add(sample{group: "warm", status: 200, start: start.Add(time.Duration(i) * 10 * time.Millisecond),
			end: start.Add(time.Duration(i)*10*time.Millisecond + 10*time.Millisecond)})
	}
	// The warm phase took 100 ms for 10 requests (100 req/s), not the 1.1 s total wall time.
	if s := warm.stats(); s.ThroughputRPS < 90 || s.ThroughputRPS > 110 {
		t.Fatalf("warm throughput should use group span: %+v", s)
	}
}

func TestRunUpstreamWithoutPortUsesDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()
	actual := strings.TrimPrefix(srv.URL, "http://")
	var mu sync.Mutex
	var dialed []string
	cand := []Candidate{{Path: "/index.html", ETag: `"a"`}}
	res, err := Run(context.Background(), Options{
		Upstream: "http://origin.invalid", Host: "site.invalid",
		Requests: 3, Concurrency: 1, MaxSeconds: 5,
		Dialer: func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			dialed = append(dialed, addr)
			mu.Unlock()
			return (&net.Dialer{}).DialContext(ctx, network, actual)
		},
	}, cand)
	if err != nil {
		t.Fatal(err)
	}
	if res.Overall.Count != 3 || res.Overall.Errors != 0 {
		t.Fatalf("result: %+v", res.Overall)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(dialed) == 0 {
		t.Fatal("dialer never called")
	}
	for _, addr := range dialed {
		if addr != "origin.invalid:80" {
			t.Fatalf("dialed %q, want origin.invalid:80", addr)
		}
	}
	for _, tc := range []struct{ raw, want string }{
		{"http://origin.invalid", "origin.invalid:80"},
		{"https://origin.invalid", "origin.invalid:443"},
		{"http://origin.invalid:8080", "origin.invalid:8080"},
		{"http://[2001:db8::1]", "[2001:db8::1]:80"},
	} {
		u, err := url.Parse(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := dialAddress(u); got != tc.want {
			t.Fatalf("dialAddress(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
