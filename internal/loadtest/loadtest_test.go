package loadtest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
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
