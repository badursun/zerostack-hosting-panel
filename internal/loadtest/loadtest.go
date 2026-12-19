// Package loadtest runs the bounded local load test against the origin upstream (P8). It
// never resolves site domains: requests go to the configured local origin upstream with the
// site domain in the Host header, and the dialer refuses any other address.
package loadtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

// Hard caps (P8).
const (
	MaxRequests    = 10000
	MaxConcurrency = 100
	MaxSeconds     = 30
	Note           = "These numbers measure this server on this machine, not real users across the internet."
)

// Presets.
type Preset struct {
	Name        string
	Requests    int
	Concurrency int
	MaxSeconds  int
}

var presets = []Preset{
	{"light", 500, 10, MaxSeconds},
	{"standard", 2000, 50, MaxSeconds},
	{"heavy", 10000, 100, MaxSeconds},
}

// LookupPreset returns a named preset.
func LookupPreset(name string) (Preset, bool) {
	for _, p := range presets {
		if p.Name == name {
			return p, true
		}
	}
	return Preset{}, false
}

// Candidate is one path selected from the site index for the request mix.
type Candidate struct {
	Path  string
	BR    bool
	GZ    bool
	ETag  string
	BRTag string
	GZTag string
}

// Options configure one load test.
type Options struct {
	Upstream    string // local origin upstream URL, e.g. http://127.0.0.1:8081
	Host        string // Host header: the site's primary domain
	ProbeToken  string // marks the requests as the panel's own, so that they are not counted as visits
	Requests    int
	Concurrency int
	MaxSeconds  int
	// Dialer overrides net.Dialer in tests; the upstream address is always the only target.
	Dialer func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Stats is a report row.
type Stats struct {
	Count            int            `json:"count"`
	ThroughputRPS    float64        `json:"throughput_rps"`
	AvgMS            float64        `json:"avg_ms"`
	P50MS            float64        `json:"p50_ms"`
	P95MS            float64        `json:"p95_ms"`
	P99MS            float64        `json:"p99_ms"`
	Status200        int            `json:"status_200"`
	Status304        int            `json:"status_304"`
	StatusOther      int            `json:"status_other"`
	Encodings        map[string]int `json:"encodings"` // br, gzip, identity, other
	Errors           int            `json:"errors"`
	ErrorRate        float64        `json:"error_rate"`
	BytesTransferred int64          `json:"bytes_transferred"`
}

// OriginStats is the origin process CPU/RSS observed through its internal metrics endpoint.
type OriginStats struct {
	Available     bool    `json:"available"`
	CPUStart      float64 `json:"cpu_start_seconds,omitempty"`
	CPUEnd        float64 `json:"cpu_end_seconds,omitempty"`
	CPUSeconds    float64 `json:"cpu_seconds,omitempty"`
	RSSStart      int64   `json:"rss_start_bytes,omitempty"`
	RSSEnd        int64   `json:"rss_end_bytes,omitempty"`
	RSSDeltaBytes int64   `json:"rss_delta_bytes,omitempty"`
}

// Result is the complete load test report.
type Result struct {
	Requests     int         `json:"requests"`
	Concurrency  int         `json:"concurrency"`
	MaxSeconds   int         `json:"max_seconds"`
	DurationMS   int64       `json:"duration_ms"`
	TimedOut     bool        `json:"timed_out"`
	CacheDropped bool        `json:"cache_dropped"`
	PathCount    int         `json:"path_count"`
	Overall      Stats       `json:"overall"`
	Cold         Stats       `json:"cold"`
	Warm         Stats       `json:"warm"`
	Conditional  Stats       `json:"conditional"`
	Origin       OriginStats `json:"origin"`
	Note         string      `json:"note"`
}

type sample struct {
	group    string // cold, warm, conditional
	status   int
	err      bool
	encoding string
	bytes    int64
	start    time.Time
	end      time.Time
	dur      time.Duration
}

type accumulator struct {
	count       int
	status200   int
	status304   int
	statusOther int
	errors      int
	bytes       int64
	enc         map[string]int
	durs        []time.Duration
	first, last time.Time
}

func newAccumulator() *accumulator { return &accumulator{enc: map[string]int{}} }

func (a *accumulator) add(s sample) {
	a.count++
	a.bytes += s.bytes
	a.durs = append(a.durs, s.dur)
	if !s.start.IsZero() && (a.first.IsZero() || s.start.Before(a.first)) {
		a.first = s.start
	}
	if !s.end.IsZero() && s.end.After(a.last) {
		a.last = s.end
	}
	enc := s.encoding
	if enc == "" {
		enc = "identity"
	}
	switch enc {
	case "br", "gzip", "identity":
	default:
		enc = "other"
	}
	a.enc[enc]++
	if s.err {
		a.errors++
	}
	switch s.status {
	case 200:
		a.status200++
	case 304:
		a.status304++
	default:
		a.statusOther++
	}
}

// span is the wall time from the first recorded request start to the last one's end.
func (a *accumulator) span() time.Duration {
	if a.count == 0 || a.first.IsZero() || a.last.IsZero() {
		return 0
	}
	if d := a.last.Sub(a.first); d > 0 {
		return d
	}
	return 0
}

func (a *accumulator) stats() Stats {
	s := Stats{Count: a.count, Status200: a.status200, Status304: a.status304, StatusOther: a.statusOther,
		Encodings: a.enc, Errors: a.errors, BytesTransferred: a.bytes}
	if a.count > 0 {
		s.ErrorRate = float64(a.errors) / float64(a.count)
	}
	if elapsed := a.span(); elapsed > 0 {
		s.ThroughputRPS = float64(a.count) / elapsed.Seconds()
	}
	if len(a.durs) > 0 {
		durs := append([]time.Duration(nil), a.durs...)
		sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
		var total time.Duration
		for _, d := range durs {
			total += d
		}
		s.AvgMS = round3(float64(total) / float64(len(durs)) / float64(time.Millisecond))
		s.P50MS = round3(percentile(durs, 50))
		s.P95MS = round3(percentile(durs, 95))
		s.P99MS = round3(percentile(durs, 99))
	}
	return s
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }

func percentile(sorted []time.Duration, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return float64(sorted[idx]) / float64(time.Millisecond)
}

func encFor(i int) string {
	switch i % 3 {
	case 0:
		return "br"
	case 1:
		return "gzip"
	default:
		return ""
	}
}

func etagFor(c Candidate, enc string) string {
	switch enc {
	case "br":
		if c.BRTag != "" {
			return c.BRTag
		}
	case "gzip":
		if c.GZTag != "" {
			return c.GZTag
		}
	}
	return c.ETag
}

// Run executes the bounded load test. candidates are the site's page and asset paths.
func Run(ctx context.Context, opts Options, candidates []Candidate) (Result, error) {
	res := Result{Requests: opts.Requests, Concurrency: opts.Concurrency, MaxSeconds: opts.MaxSeconds,
		PathCount: len(candidates), Note: Note,
		Cold: Stats{Encodings: map[string]int{}}, Warm: Stats{Encodings: map[string]int{}},
		Conditional: Stats{Encodings: map[string]int{}}, Overall: Stats{Encodings: map[string]int{}}}
	if len(candidates) == 0 {
		return res, errors.New("loadtest: no paths")
	}
	if opts.Requests < 1 || opts.Requests > MaxRequests || opts.Concurrency < 1 || opts.Concurrency > MaxConcurrency ||
		opts.MaxSeconds < 1 || opts.MaxSeconds > MaxSeconds {
		return res, errors.New("loadtest: limits exceeded")
	}
	base, err := url.Parse(opts.Upstream)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return res, fmt.Errorf("loadtest: invalid upstream %q", opts.Upstream)
	}
	upstreamAddr := dialAddress(base)
	dial := opts.Dialer
	if dial == nil {
		nd := &net.Dialer{Timeout: 10 * time.Second}
		dial = nd.DialContext
	}
	tr := &http.Transport{
		DisableCompression:  true,
		MaxIdleConns:        opts.Concurrency * 2,
		MaxIdleConnsPerHost: opts.Concurrency * 2,
		IdleConnTimeout:     30 * time.Second,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			// Only the local origin upstream may ever be dialed; a site domain is never resolved.
			if addr != upstreamAddr {
				return nil, fmt.Errorf("loadtest: refusing to dial %s", addr)
			}
			return dial(dctx, network, upstreamAddr)
		},
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(opts.MaxSeconds)*time.Second)
	defer cancel()

	groups := map[string]*accumulator{"cold": newAccumulator(), "warm": newAccumulator(), "conditional": newAccumulator(), "overall": newAccumulator()}
	samples := make(chan sample, 256)
	var collector sync.WaitGroup
	collector.Add(1)
	go func() {
		defer collector.Done()
		for s := range samples {
			groups["overall"].add(s)
			groups[s.group].add(s)
		}
	}()

	do := func(c Candidate, encIdx int, conditional bool, group string) {
		reqStart := time.Now()
		emit := func(s sample) {
			s.start = reqStart
			s.end = time.Now()
			s.dur = s.end.Sub(reqStart)
			samples <- s
		}
		enc := encFor(encIdx)
		u := *base
		u.Path = c.Path
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		req, err := http.NewRequestWithContext(runCtx, http.MethodGet, u.String(), nil)
		if err != nil {
			emit(sample{group: group, err: true})
			return
		}
		req.Host = opts.Host
		if opts.ProbeToken != "" {
			req.Header.Set(manifest.ProbeHeader, opts.ProbeToken)
		}
		switch enc {
		case "br", "gzip":
			req.Header.Set("Accept-Encoding", enc)
		default:
			req.Header.Set("Accept-Encoding", "identity")
		}
		if conditional {
			if tag := etagFor(c, enc); tag != "" {
				req.Header.Set("If-None-Match", tag)
			} else {
				conditional = false
				if group == "conditional" {
					group = "warm"
				}
			}
		}
		resp, err := client.Do(req)
		if err != nil {
			// Requests cut off when the load test's own deadline expires are not errors.
			if runCtx.Err() != nil {
				return
			}
			emit(sample{group: group, err: true})
			return
		}
		n, readErr := io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if readErr != nil && runCtx.Err() != nil {
			return
		}
		s := sample{group: group, status: resp.StatusCode, encoding: resp.Header.Get("Content-Encoding"),
			bytes: n}
		if readErr != nil || (resp.StatusCode != 200 && resp.StatusCode != 304) {
			s.err = true
		}
		emit(s)
	}

	// Cold pass: one sequential request per path after dropping the origin's index cache.
	coldCount := len(candidates)
	if coldCount > opts.Requests {
		coldCount = opts.Requests
	}
	for i := 0; i < coldCount; i++ {
		if runCtx.Err() != nil {
			res.TimedOut = true
			break
		}
		do(candidates[i], i, false, "cold")
	}
	// Warm + conditional pass with the configured concurrency.
	remaining := opts.Requests - coldCount
	if remaining > 0 && runCtx.Err() == nil {
		jobs := make(chan int)
		var wg sync.WaitGroup
		workers := min(opts.Concurrency, remaining)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := range jobs {
					if runCtx.Err() != nil {
						return
					}
					pathIdx := j % len(candidates)
					encIdx := coldCount + j
					conditional := j%10 < 3 // 30 % conditional requests with current ETags
					group := "warm"
					if conditional {
						group = "conditional"
					}
					do(candidates[pathIdx], encIdx, conditional, group)
				}
			}()
		}
		for j := 0; j < remaining; j++ {
			select {
			case jobs <- j:
			case <-runCtx.Done():
				res.TimedOut = true
			}
			if runCtx.Err() != nil {
				break
			}
		}
		close(jobs)
		wg.Wait()
		if runCtx.Err() != nil {
			res.TimedOut = true
		}
	}
	close(samples)
	collector.Wait()
	elapsed := time.Since(start)
	res.DurationMS = elapsed.Milliseconds()
	for _, g := range []string{"overall", "cold", "warm", "conditional"} {
		stats := groups[g].stats()
		switch g {
		case "overall":
			res.Overall = stats
		case "cold":
			res.Cold = stats
		case "warm":
			res.Warm = stats
		case "conditional":
			res.Conditional = stats
		}
	}
	if res.Overall.Count == 0 && runCtx.Err() != nil {
		res.TimedOut = true
	}
	return res, nil
}

// dialAddress returns the host:port the transport dials for the upstream URL, with the
// scheme's default port when the URL omits one.
func dialAddress(base *url.URL) string {
	port := base.Port()
	if port == "" {
		if base.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(base.Hostname(), port)
}

// Admin talks to origin's internal health/metrics listener.
type Admin struct {
	BaseURL string
	Client  *http.Client
}

func (a *Admin) httpClient() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 5 * time.Second}
}

// DropCache asks origin to drop its cached indexes (POST /cache/drop).
func (a *Admin) DropCache(ctx context.Context) error {
	if a == nil || a.BaseURL == "" {
		return errors.New("loadtest: origin admin URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(a.BaseURL, "/")+"/cache/drop", nil)
	if err != nil {
		return err
	}
	res, err := a.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("loadtest: cache drop: %w", err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("loadtest: cache drop: HTTP %d", res.StatusCode)
	}
	return nil
}

// ProcessStats reads origin's cpu_seconds and rss_bytes from GET /metrics.
func (a *Admin) ProcessStats(ctx context.Context) (cpu float64, rss int64, err error) {
	if a == nil || a.BaseURL == "" {
		return 0, 0, errors.New("loadtest: origin admin URL not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(a.BaseURL, "/")+"/metrics", nil)
	if err != nil {
		return 0, 0, err
	}
	res, err := a.httpClient().Do(req)
	if err != nil {
		return 0, 0, fmt.Errorf("loadtest: origin metrics: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, 0, fmt.Errorf("loadtest: origin metrics: HTTP %d", res.StatusCode)
	}
	var m struct {
		CPU float64 `json:"cpu_seconds"`
		RSS int64   `json:"rss_bytes"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&m); err != nil {
		return 0, 0, fmt.Errorf("loadtest: origin metrics: %w", err)
	}
	return m.CPU, m.RSS, nil
}
