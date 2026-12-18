// Command benchload is the load generator used by scripts/bench.sh for the P8 benchmark
// report. It drives the local origin upstream with Host: alpha.example.com for a fixed
// duration at a fixed concurrency, mixing Accept-Encoding values, and reads origin's CPU and
// RSS from its internal /metrics listener before and after the run.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var paths = []string{
	"/", "/about/index.html", "/hakkimizda.html",
	"/css/style.css", "/assets/app.3f9a1c2b.js", "/js/legacy.js",
	"/img/logo.svg", "/img/photo.png",
}

type report struct {
	Requests    int     `json:"requests"`
	Concurrency int     `json:"concurrency"`
	DurationS   float64 `json:"duration_s"`
	Throughput  float64 `json:"throughput_rps"`
	AvgMS       float64 `json:"avg_ms"`
	P50MS       float64 `json:"p50_ms"`
	P95MS       float64 `json:"p95_ms"`
	P99MS       float64 `json:"p99_ms"`
	Status200   int     `json:"status_200"`
	Status304   int     `json:"status_304"`
	StatusOther int     `json:"status_other"`
	Errors      int     `json:"errors"`
	Bytes       int64   `json:"bytes_transferred"`
	CPUSeconds  float64 `json:"origin_cpu_seconds"`
	CPUPercent  float64 `json:"origin_cpu_percent"`
	RSSStart    int64   `json:"origin_rss_start_bytes"`
	RSSEnd      int64   `json:"origin_rss_end_bytes"`
	RSSDeltaMB  float64 `json:"origin_rss_delta_mb"`
	Host        string  `json:"host"`
	PathCount   int     `json:"path_count"`
}

func metrics(ctx context.Context, admin string) (cpu float64, rss int64, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(admin, "/")+"/metrics", nil)
	if err != nil {
		return 0, 0, err
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, 0, fmt.Errorf("metrics HTTP %d", res.StatusCode)
	}
	var m struct {
		CPU float64 `json:"cpu_seconds"`
		RSS int64   `json:"rss_bytes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&m); err != nil {
		return 0, 0, err
	}
	return m.CPU, m.RSS, nil
}

type sample struct {
	status int
	err    bool
	bytes  int64
	durMS  float64
}

func main() {
	upstream := flag.String("upstream", "", "local origin upstream URL, e.g. http://127.0.0.1:18081")
	admin := flag.String("admin", "", "origin admin URL, e.g. http://127.0.0.1:18091")
	host := flag.String("host", "alpha.example.com", "Host header (sample site)")
	duration := flag.Duration("duration", 30*time.Second, "run duration")
	concurrency := flag.Int("concurrency", 100, "concurrent workers")
	jsonOut := flag.Bool("json", false, "print the report as JSON")
	flag.Parse()
	if *upstream == "" || *admin == "" || *duration <= 0 || *concurrency <= 0 {
		fmt.Fprintln(os.Stderr, "benchload: --upstream, --admin, --duration and --concurrency are required")
		os.Exit(2)
	}
	base, err := url.Parse(*upstream)
	if err != nil || base.Host == "" || (base.Scheme != "http" && base.Scheme != "https") {
		fmt.Fprintf(os.Stderr, "benchload: invalid upstream %q\n", *upstream)
		os.Exit(2)
	}
	upstreamAddr := base.Host
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	tr := &http.Transport{
		DisableCompression:  true,
		MaxIdleConns:        *concurrency * 2,
		MaxIdleConnsPerHost: *concurrency * 2,
		IdleConnTimeout:     30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != upstreamAddr {
				return nil, fmt.Errorf("benchload: refusing to dial %s", addr)
			}
			return dialer.DialContext(ctx, network, upstreamAddr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	cpu0, rss0, err := metrics(context.Background(), *admin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchload: origin metrics before: %v\n", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), *duration)
	defer cancel()
	start := time.Now()
	results := make([][]sample, *concurrency)
	var wg sync.WaitGroup
	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			var local []sample
			i := worker
			for ctx.Err() == nil {
				pth := paths[i%len(paths)]
				encIdx := i % 3
				i += *concurrency
				u := *base
				u.Path = pth
				u.RawQuery = ""
				req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
				if rerr != nil {
					local = append(local, sample{err: true})
					continue
				}
				req.Host = *host
				switch encIdx {
				case 0:
					req.Header.Set("Accept-Encoding", "br")
				case 1:
					req.Header.Set("Accept-Encoding", "gzip")
				default:
					req.Header.Set("Accept-Encoding", "identity")
				}
				t0 := time.Now()
				res, derr := client.Do(req)
				if derr != nil {
					if ctx.Err() == nil {
						local = append(local, sample{err: true, durMS: float64(time.Since(t0)) / float64(time.Millisecond)})
					}
					continue
				}
				n, rerr := io.Copy(io.Discard, res.Body)
				res.Body.Close()
				s := sample{status: res.StatusCode, bytes: n, durMS: float64(time.Since(t0)) / float64(time.Millisecond)}
				if rerr != nil || (res.StatusCode != 200 && res.StatusCode != 304) {
					s.err = true
				}
				local = append(local, s)
			}
			results[worker] = local
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start)
	cpu1, rss1, err := metrics(context.Background(), *admin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "benchload: origin metrics after: %v\n", err)
		os.Exit(1)
	}
	r := report{Concurrency: *concurrency, DurationS: elapsed.Seconds(), Host: *host, PathCount: len(paths),
		RSSStart: rss0, RSSEnd: rss1, RSSDeltaMB: float64(rss1-rss0) / (1 << 20)}
	r.CPUSeconds = math.Round((cpu1-cpu0)*1000) / 1000
	if r.DurationS > 0 {
		r.CPUPercent = math.Round((cpu1-cpu0)/r.DurationS*1000) / 10
	}
	var durs []float64
	total := 0.0
	for _, list := range results {
		for _, s := range list {
			r.Requests++
			r.Bytes += s.bytes
			total += s.durMS
			durs = append(durs, s.durMS)
			if s.err {
				r.Errors++
			}
			switch s.status {
			case 200:
				r.Status200++
			case 304:
				r.Status304++
			default:
				r.StatusOther++
			}
		}
	}
	if r.Requests > 0 {
		r.AvgMS = math.Round(total/float64(r.Requests)*1000) / 1000
		sort.Float64s(durs)
		pct := func(p float64) float64 {
			idx := int(math.Ceil(p/100*float64(len(durs)))) - 1
			if idx < 0 {
				idx = 0
			}
			if idx >= len(durs) {
				idx = len(durs) - 1
			}
			return math.Round(durs[idx]*1000) / 1000
		}
		r.P50MS, r.P95MS, r.P99MS = pct(50), pct(95), pct(99)
	}
	if r.DurationS > 0 {
		r.Throughput = math.Round(float64(r.Requests)/r.DurationS*10) / 10
	}
	if *jsonOut {
		b, _ := json.Marshal(r)
		fmt.Println(string(b))
		return
	}
	fmt.Printf("requests=%d throughput=%.1f/s p50=%.2fms p95=%.2fms p99=%.2fms errors=%d cpu=%.1f%% rss_delta=%.1fMB\n",
		r.Requests, r.Throughput, r.P50MS, r.P95MS, r.P99MS, r.Errors, r.CPUPercent, r.RSSDeltaMB)
}
