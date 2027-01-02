package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func mustAddr(t *testing.T, raw string) netip.Addr {
	t.Helper()
	a, err := netip.ParseAddr(raw)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAddressPolicyAndUserinfo(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", // scan-private:allow (reserved ranges)
		"192.0.2.1", "198.51.100.1", "203.0.113.1", "224.0.0.1", "240.0.0.1", "0.0.0.0", // scan-private:allow (reserved ranges)
		"::1", "fc00::1", "fe80::1", "2001:db8::1", "64:ff9b::a00:1", "::ffff:10.0.0.1",
	} {
		ip := mustAddr(t, raw)
		if addressAllowed(ip, false) {
			t.Errorf("reserved/private address %s was allowed", raw)
		}
	}
	for _, raw := range []string{"127.0.0.1", "::1"} {
		if !addressAllowed(mustAddr(t, raw), true) {
			t.Errorf("loopback %s should be allowed for a loopback start", raw)
		}
	}
	if addressAllowed(mustAddr(t, "10.0.0.1"), true) {
		t.Error("loopback mode must not allow private RFC1918 addresses")
	}
	for _, raw := range []string{"93.184.216.34", "2606:4700:4700::1111"} { // scan-private:allow (public test address)
		if !addressAllowed(mustAddr(t, raw), false) {
			t.Errorf("public address %s was refused", raw)
		}
	}

	resolved := map[string][]netip.Addr{
		"example.com":     {mustAddr(t, "93.184.216.34")},                          // scan-private:allow
		"private.example": {mustAddr(t, "10.0.0.5")},                               // scan-private:allow
		"mixed.example":   {mustAddr(t, "93.184.216.34"), mustAddr(t, "10.0.0.5")}, // scan-private:allow
	}
	policy := &requestPolicy{
		scope: newScope(mustURL(t, "https://example.com/")),
		resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			if addrs, ok := resolved[host]; ok {
				return addrs, nil
			}
			return nil, errors.New("no such host")
		},
	}
	for _, raw := range []string{
		"https://user:pass@example.com/",
		"https://example.com\u0040evil.example/", // escaped @ keeps the userinfo case without a literal address
		"https://blog.example.com/",
		"https://example.com:8443/",
		"https://private.example/",
		"https://mixed.example/",
	} {
		if err := policy.checkURL(context.Background(), mustURL(t, raw)); err == nil {
			t.Errorf("checkURL allowed %s", raw)
		}
	}
	if err := policy.checkURL(context.Background(), mustURL(t, "https://example.com/a")); err != nil {
		t.Errorf("public same-site URL refused: %v", err)
	}
	if allow, external, _ := policy.allowBrowserRequest(context.Background(), mustURL(t, "https://other.example/x")); allow || !external {
		t.Errorf("out-of-scope request allow=%v external=%v", allow, external)
	}
	if allow, _, _ := policy.allowBrowserRequest(context.Background(), mustURL(t, "https://user:pw@example.com/x")); allow {
		t.Error("userinfo request was allowed")
	}
	if allow, _, _ := policy.allowBrowserRequest(context.Background(), mustURL(t, "ws://example.com/socket")); allow {
		t.Error("websocket request was allowed")
	}
	if allow, _, _ := policy.allowBrowserRequest(context.Background(), mustURL(t, "data:text/plain,ok")); !allow {
		t.Error("data URL was blocked")
	}
	if _, err := cleanPageURL("https://user:pw@example.com/"); err == nil {
		t.Error("cleanPageURL accepted userinfo")
	}
	if !newScope(mustURL(t, "https://example.com/")).allows(mustURL(t, "http://www.example.com/")) {
		t.Error("scope should allow www/http")
	}
	if newScope(mustURL(t, "https://example.com/")).allows(mustURL(t, "https://user:pw@example.com/")) {
		t.Error("scope allowed userinfo")
	}
}

func TestStartURLPrivateOrReservedRefused(t *testing.T) {
	for _, raw := range []string{
		"http://169.254.169.254/latest/meta-data", // scan-private:allow (reserved test address)
		"http://10.0.0.5/",
		"https://user:pass@example.com/",
	} {
		opts := defaultOptions()
		opts.StartURL = raw
		if col, _, err := runCrawl(context.Background(), opts); err == nil {
			if col != nil {
				col.cleanup()
			}
			t.Errorf("start URL %s was accepted", raw)
		}
	}
}

func TestRobotsCrawlDelaySizeAndRedirects(t *testing.T) {
	if d, capped := crawlDelayFor(200*time.Millisecond, 2*time.Minute); d != maxCrawlDelay || !capped {
		t.Errorf("crawlDelayFor huge robots = %v capped=%v, want %v true", d, capped, maxCrawlDelay)
	}
	if d, capped := crawlDelayFor(200*time.Millisecond, time.Second); d != time.Second || capped {
		t.Errorf("crawlDelayFor normal robots = %v capped=%v", d, capped)
	}
	if _, err := parseSeconds("NaN"); err == nil {
		t.Error("NaN crawl-delay accepted")
	}
	if _, err := parseSeconds("Inf"); err == nil {
		t.Error("Inf crawl-delay accepted")
	}
	if d, err := parseSeconds("1e30"); err != nil || d != time.Duration(1e6)*time.Second {
		t.Errorf("huge crawl-delay = %v %v", d, err)
	}

	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = io.WriteString(w, "User-agent: *\nAllow: /\n")
	}))
	defer target.Close()
	var sourceHits atomic.Int32
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sourceHits.Add(1)
		if r.URL.Path == "/robots.txt" {
			http.Redirect(w, r, target.URL+"/robots.txt", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer source.Close()
	policy := newRequestPolicy(mustURL(t, source.URL+"/"))
	client := newPolicyClient(policy, 5*time.Second)
	if rules := fetchRobots(client, mustURL(t, source.URL+"/"), "test"); rules.disallow || len(rules.rules) != 0 {
		t.Errorf("redirect out of scope returned rules: %+v", rules)
	}
	if targetHits.Load() != 0 {
		t.Fatalf("robots redirect reached the other server %d times", targetHits.Load())
	}

	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/robots.txt" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, "User-agent: *\nDisallow: /secret/\n")
		chunk := bytes.Repeat([]byte("a"), 32<<10)
		for left := maxRobotsBytes + 32<<10; left > 0; left -= len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				return
			}
		}
	}))
	defer big.Close()
	bigPolicy := newRequestPolicy(mustURL(t, big.URL+"/"))
	bigClient := newPolicyClient(bigPolicy, 5*time.Second)
	if rules := fetchRobots(bigClient, mustURL(t, big.URL+"/"), "test"); !rules.disallow {
		t.Error("oversized robots.txt was not treated as disallow")
	}
}

func TestMaskingAndFileNames(t *testing.T) {
	raw := "https://example.com/p?email=alice@example.com&token=verysecrettoken1234567890&id=5&q=hello"
	masked := maskURLString(raw)
	for _, secret := range []string{"alice@example.com", "verysecrettoken1234567890"} {
		if strings.Contains(masked, secret) {
			t.Errorf("maskURLString leaked %q: %s", secret, masked)
		}
	}
	if !strings.Contains(masked, "id=5") || !strings.Contains(masked, "q=hello") || !strings.Contains(masked, "REDACTED") {
		t.Errorf("maskURLString = %s", masked)
	}
	if got := maskPathQuery("/p?email=alice@example.com&x=1"); strings.Contains(got, "alice@example.com") || !strings.Contains(got, "x=1") {
		t.Errorf("maskPathQuery = %s", got)
	}
	if got := maskURLString("https://user:pw@example.com/"); strings.Contains(got, "user") || strings.Contains(got, "pw") {
		t.Errorf("userinfo leaked: %s", got)
	}
	frag := maskURLString("https://external.example/cb#access_token=securefragmenttoken&email=alice@example.com&state=ok")
	if strings.Contains(frag, "securefragmenttoken") || !strings.Contains(frag, "state=ok") || !strings.Contains(frag, "REDACTED") {
		t.Errorf("fragment masking = %s", frag)
	}
	camel := maskURLString("https://example.com/p?accessToken=short1&sessionId=short2&apiKey=short3&id=5")
	for _, secret := range []string{"short1", "short2", "short3"} {
		if strings.Contains(camel, secret) {
			t.Errorf("camelCase key value leaked %q: %s", secret, camel)
		}
	}
	if !strings.Contains(camel, "id=5") {
		t.Errorf("camelCase masking changed a safe value: %s", camel)
	}
	pathSeg := pagePath(mustURL(t, "https://example.com/users/alice@example.com/index.html"))
	if strings.Contains(pathSeg, "alice") {
		t.Errorf("email path segment leaked into file name: %s", pathSeg)
	}
	if maskedPath := maskURLString("https://example.com/users/alice@example.com/page"); strings.Contains(maskedPath, "alice") {
		t.Errorf("email path segment leaked into report URL: %s", maskedPath)
	}
	uuid := "550e8400-e29b-41d4-a716-446655440000"
	if p := pagePath(mustURL(t, "https://example.com/reset/"+uuid)); strings.Contains(p, "550e8400") {
		t.Errorf("UUID path segment leaked into file name: %s", p)
	}
	if m := maskURLString("https://example.com/reset/" + uuid); strings.Contains(m, "550e8400") {
		t.Errorf("UUID path segment leaked into report URL: %s", m)
	}

	tokenQuery := "https://example.com/page?token=verysecrettoken1234567890&id=5"
	path := pagePath(mustURL(t, tokenQuery))
	if strings.Contains(path, "verysecrettoken1234567890") {
		t.Errorf("token in file name: %s", path)
	}
	if len(path) > 80 {
		t.Errorf("sensitive file name too long: %s", path)
	}
	long := pagePath(mustURL(t, "https://example.com/page?q=this-is-a-very-long-query-value-for-file-name"))
	if strings.Contains(long, "very-long-query-value") || len(long) > 80 {
		t.Errorf("long query in file name: %s", long)
	}
	if got := assetPath(mustURL(t, "https://example.com/a.png?email=alice@example.com")); strings.Contains(got, "alice") {
		t.Errorf("email in asset file name: %s", got)
	}

	fs := &finalStore{redirects: map[string]string{
		"/old?email=alice@example.com&id=5": "/new.html",
	}}
	list := fs.redirectList()
	if len(list) != 1 || strings.Contains(list[0].From, "alice@example.com") || !strings.Contains(list[0].From, "REDACTED") {
		t.Fatalf("redirect not masked: %+v", list)
	}
}

func TestDownloaderEnforcesSizeLimitsWhileStreaming(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/big":
			w.Header().Set("Content-Length", "200")
			_, _ = w.Write(bytes.Repeat([]byte("x"), 200))
		case "/chunked":
			fl := w.(http.Flusher)
			fl.Flush()
			for i := 0; i < 200; i++ {
				_, _ = w.Write(bytes.Repeat([]byte("y"), 1024))
				fl.Flush()
			}
		case "/six":
			_, _ = io.WriteString(w, "123456")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	policy := newRequestPolicy(mustURL(t, srv.URL+"/"))

	// A known Content-Length over the per-file limit is refused before the body is read.
	dir := t.TempDir()
	opts := defaultOptions()
	opts.MaxFileSize, opts.MaxTotalSize, opts.Timeout = 50, 1<<20, 5*time.Second
	d := newDownloader(opts, policy, dir)
	if _, _, _, err := d.download(context.Background(), mustURL(t, srv.URL+"/big"), "GET", nil, nil); err == nil || !strings.Contains(err.Error(), "max-file-size") {
		t.Fatalf("big download error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("oversized download left files: %v", entries)
	}

	// An unknown length is cut off while streaming; the whole body is never read or kept.
	dir = t.TempDir()
	d = newDownloader(opts, policy, dir)
	_, _, _, err := d.download(context.Background(), mustURL(t, srv.URL+"/chunked"), "GET", nil, nil)
	if err == nil || !strings.Contains(err.Error(), "max-file-size") {
		t.Fatalf("chunked download error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("streamed oversized download left files: %v", entries)
	}
	d.mu.Lock()
	totalRead := d.total
	d.mu.Unlock()
	if totalRead >= 200*1024 {
		t.Fatalf("streaming read the whole body (%d bytes) before stopping", totalRead)
	}

	// The total limit is shared between downloads and stops the next one during reading.
	dir = t.TempDir()
	opts.MaxFileSize, opts.MaxTotalSize = 100, 10
	d = newDownloader(opts, policy, dir)
	if _, _, _, err := d.download(context.Background(), mustURL(t, srv.URL+"/six"), "GET", nil, nil); err != nil {
		t.Fatalf("first download: %v", err)
	}
	if _, _, _, err := d.download(context.Background(), mustURL(t, srv.URL+"/six?again=1"), "GET", nil, nil); err == nil || !strings.Contains(err.Error(), "max-total-size") {
		t.Fatalf("second download error = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("total-limited download left %d files, want 1", len(entries))
	}
}

func TestSecurityFixtureBlocksRequestsMasksOutputAndLimits(t *testing.T) {
	chrome := findChrome(t)
	targetHits := atomic.Int32{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = io.WriteString(w, "SECRET-TARGET")
	}))
	defer target.Close()

	pageOne := `<!doctype html><html><body>
<h1>Security fixture</h1>
<script>fetch("` + target.URL + `/secret").catch(function(){});</script>
<a href="/masked?email=alice@example.com&token=verysecrettoken1234567890&id=5">Masked</a>
<a href="/long?q=this-is-a-very-long-query-value-for-file-name">Long</a>
</body></html>`
	maskedPage := `<!doctype html><html><body>Masked page</body></html>`
	longPage := `<!doctype html><html><body>Long page</body></html>`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/robots.txt":
			_, _ = io.WriteString(w, "User-agent: *\nDisallow: /private/\n")
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, pageOne)
		case "/masked", "/long":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if r.URL.Path == "/masked" {
				_, _ = io.WriteString(w, maskedPage)
			} else {
				_, _ = io.WriteString(w, longPage)
			}
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte("p"), 1000))
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()

	opts := defaultOptions()
	opts.StartURL = site.URL + "/"
	opts.Chrome = chrome
	opts.Concurrency = 1
	opts.Delay = 10 * time.Millisecond
	opts.Timeout = 15 * time.Second
	opts.MaxPages = 20
	opts.MaxDepth = 2
	opts.UserAgent = "ZeroStack-siteexport-test/0.1"
	col, _, err := runCrawl(context.Background(), opts)
	if err != nil {
		t.Fatalf("runCrawl: %v", err)
	}
	t.Cleanup(col.cleanup)
	fs := col.finalize()
	rep := buildReport(opts, col, fs)
	if targetHits.Load() != 0 {
		t.Fatalf("request reached an out-of-scope target %d times", targetHits.Load())
	}
	if rep.CrawlDelayMs != opts.Delay.Milliseconds() {
		t.Fatalf("crawl delay report = %d, want %d", rep.CrawlDelayMs, opts.Delay.Milliseconds())
	}
	md := markdownReport(rep)
	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"alice@example.com", "verysecrettoken1234567890", "this-is-a-very-long-query-value-for-file-name"} {
		if strings.Contains(md, secret) || strings.Contains(string(rawJSON), secret) {
			t.Errorf("report leaked %q", secret)
		}
		for p := range fs.files {
			if strings.Contains(p, secret) {
				t.Errorf("file name leaked %q: %s", secret, p)
			}
		}
	}
	red := fs.redirectList()
	foundMasked := false
	for _, e := range red {
		if strings.Contains(e.From, "/masked?") {
			foundMasked = true
			if strings.Contains(e.From, "alice@example.com") || !strings.Contains(e.From, "REDACTED") {
				t.Errorf("masked redirect leaked: %+v", e)
			}
			if _, ok := fs.files[strings.TrimPrefix(e.To, "/")+"index.html"]; !ok {
				t.Errorf("masked redirect target missing: %+v", e)
			}
		}
	}
	if !foundMasked {
		t.Errorf("masked page redirect missing: %+v", red)
	}
}

func TestNonGETResponseNotReplayed(t *testing.T) {
	chrome := findChrome(t)
	var postHits atomic.Int32
	page := `<!doctype html><html><body><script>fetch('/api/subscribe',{method:'POST',body:'x'}).then(function(r){return r.text()}).then(function(t){document.body.dataset.r=t})</script></body></html>`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, page)
		case "/api/subscribe":
			postHits.Add(1)
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, "created")
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	opts := defaultOptions()
	opts.StartURL = site.URL + "/"
	opts.Chrome = chrome
	opts.Concurrency = 1
	opts.Delay = 10 * time.Millisecond
	opts.Timeout = 10 * time.Second
	opts.UserAgent = "ZeroStack-siteexport-test/0.1"
	col, _, err := runCrawl(context.Background(), opts)
	if err != nil {
		t.Fatalf("runCrawl: %v", err)
	}
	t.Cleanup(col.cleanup)
	fs := col.finalize()
	rep := buildReport(opts, col, fs)
	if postHits.Load() != 1 {
		t.Fatalf("POST request ran %d times, want exactly the browser's one", postHits.Load())
	}
	foundFailure := false
	for _, f := range rep.Failures {
		if strings.Contains(f.URL, "/api/subscribe") && strings.Contains(f.Reason, "side effects") {
			foundFailure = true
		}
	}
	if !foundFailure {
		t.Errorf("POST response failure missing: %+v", rep.Failures)
	}
	foundDynamic := false
	for _, e := range rep.DynamicEndpoints {
		if strings.Contains(e, "/api/subscribe") {
			foundDynamic = true
		}
	}
	if !foundDynamic {
		t.Errorf("POST dynamic endpoint missing: %v", rep.DynamicEndpoints)
	}
}

func TestRedirectOutsideSiteBlockedBeforeSend(t *testing.T) {
	chrome := findChrome(t)
	var targetHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHits.Add(1)
		_, _ = io.WriteString(w, "<html><body>outside</body></html>")
	}))
	defer target.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/landing", http.StatusFound)
	}))
	defer site.Close()
	opts := defaultOptions()
	opts.StartURL = site.URL + "/"
	opts.Chrome = chrome
	opts.Concurrency = 1
	opts.Delay = time.Millisecond
	opts.Timeout = 10 * time.Second
	opts.UserAgent = "ZeroStack-siteexport-test/0.1"
	col, _, err := runCrawl(context.Background(), opts)
	if err == nil {
		if col != nil {
			col.cleanup()
		}
		t.Fatal("main document redirect outside the site did not fail")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target was contacted %d times", targetHits.Load())
	}
}

func TestChromeAssetSizeLimits(t *testing.T) {
	chrome := findChrome(t)
	page := `<!doctype html><html><body><img src="/big.png"></body></html>`
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, page)
		case "/big.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(bytes.Repeat([]byte("p"), 1000))
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	for _, tc := range []struct {
		name   string
		file   int64
		total  int64
		reason string
	}{
		{"per-file limit", 500, 1 << 20, "-max-file-size"},
		{"total limit", 5000, int64(len(page)) + 50, "-max-total-size"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := defaultOptions()
			opts.StartURL = site.URL + "/"
			opts.Chrome = chrome
			opts.Concurrency = 1
			opts.Delay = time.Millisecond
			opts.Timeout = 10 * time.Second
			opts.MaxFileSize, opts.MaxTotalSize = tc.file, tc.total
			opts.UserAgent = "ZeroStack-siteexport-test/0.1"
			col, _, err := runCrawl(context.Background(), opts)
			if err != nil {
				t.Fatalf("runCrawl: %v", err)
			}
			t.Cleanup(col.cleanup)
			fs := col.finalize()
			rep := buildReport(opts, col, fs)
			if _, ok := fs.files["index.html"]; !ok {
				t.Errorf("page was not saved: %v", sortedKeys(fs.files))
			}
			found := false
			for _, f := range rep.Failures {
				if strings.Contains(f.URL, "/big.png") && strings.Contains(f.Reason, tc.reason) {
					found = true
				}
			}
			if !found {
				t.Errorf("missing %s failure: %+v", tc.reason, rep.Failures)
			}
			for p := range fs.files {
				if strings.Contains(p, "big") {
					t.Errorf("oversized asset was saved: %s", p)
				}
			}
		})
	}
}

func TestCrawlDelayReport(t *testing.T) {
	col := newCollector(newScope(mustURL(t, "https://example.com/")))
	col.noteCrawlDelay(maxCrawlDelay, 15*time.Minute, true)
	fs := col.finalize()
	rep := buildReport(Options{StartURL: "https://example.com/"}, col, fs)
	if rep.CrawlDelayMs != maxCrawlDelay.Milliseconds() || rep.RobotsCrawlDelayMs != (15*time.Minute).Milliseconds() || !rep.CrawlDelayCapped {
		t.Fatalf("report delay = %+v", rep)
	}
	md := markdownReport(rep)
	if !strings.Contains(md, "capped at 30s") || !strings.Contains(md, "robots.txt asked for 15m0s") {
		t.Errorf("markdown crawl delay:\n%s", md)
	}
}

func TestDownloaderContextCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fl := w.(http.Flusher)
		fl.Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	policy := newRequestPolicy(mustURL(t, srv.URL+"/"))
	opts := defaultOptions()
	opts.Timeout = 2 * time.Second
	dir := t.TempDir()
	d := newDownloader(opts, policy, dir)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, _, _, err := d.download(ctx, mustURL(t, srv.URL+"/slow"), "GET", nil, nil); err == nil {
		t.Fatal("cancelled download succeeded")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("cancelled download left files: %v", entries)
	}
}
