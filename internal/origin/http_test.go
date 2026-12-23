package origin

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
)

func TestEncodingNegotiation(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	css := f.store.Files[testsite.Alpha]["/css/style.css"]
	cases := []struct{ accept, want string }{
		{"", ""},
		{"br", "br"},
		{"gzip", "gzip"},
		{"gzip, deflate, br, zstd", "br"},
		{"br;q=1, gzip;q=0.5", "br"},
		{"br;q=0.4, gzip;q=0.8", "gzip"},
		{"br;q=0", ""},
		{"br;q=0, gzip", "gzip"},
		{"x-gzip", "gzip"},
		{"*", "br"},
		{"*;q=0.5, br;q=0", "gzip"},
		{"identity", ""},
		{"deflate", ""},
		{"identity;q=0", ""}, // nothing acceptable: identity anyway
		{"br;q=abc", ""},
	}
	etags := map[string]string{}
	for _, c := range cases {
		rec := f.do("GET", testsite.AlphaHost, "/css/style.css", "Accept-Encoding", c.accept)
		if rec.Code != 200 {
			t.Fatalf("%q: %d", c.accept, rec.Code)
		}
		got := rec.Header().Get("Content-Encoding")
		if got != c.want {
			t.Errorf("Accept-Encoding %q: got %q, want %q", c.accept, got, c.want)
		}
		if rec.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("%q: Vary %q", c.accept, rec.Header().Get("Vary"))
		}
		if cl := rec.Header().Get("Content-Length"); cl != fmt.Sprint(rec.Body.Len()) {
			t.Errorf("%q: Content-Length %s, body %d", c.accept, cl, rec.Body.Len())
		}
		if !bytes.Equal(decode(t, got, rec.Body.Bytes()), css) {
			t.Errorf("%q: decoded body differs", c.accept)
		}
		if rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
			t.Errorf("%q: type %q", c.accept, rec.Header().Get("Content-Type"))
		}
		etags[got] = rec.Header().Get("ETag")
	}
	if len(etags) != 3 || etags[""] == etags["br"] || etags["br"] == etags["gzip"] {
		t.Errorf("representations need distinct ETags: %v", etags)
	}
	// Incompressible and tiny files carry no Vary and no encoding.
	for _, p := range []string{"/img/photo.png", "/tiny.txt", "/fonts/site.woff2"} {
		rec := f.do("GET", testsite.AlphaHost, p, "Accept-Encoding", "br, gzip")
		if rec.Header().Get("Content-Encoding") != "" || rec.Header().Get("Vary") != "" {
			t.Errorf("%s: enc=%q vary=%q", p, rec.Header().Get("Content-Encoding"), rec.Header().Get("Vary"))
		}
	}
}

func TestHeadersAndCachePolicy(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	cases := map[string][2]string{
		"/index.html":             {"text/html; charset=utf-8", "public, no-cache"},
		"/assets/app.3f9a1c2b.js": {"text/javascript; charset=utf-8", "public, max-age=31536000, immutable"},
		"/js/legacy.js":           {"text/javascript; charset=utf-8", "public, no-cache"},
		"/img/logo.svg":           {"image/svg+xml; charset=utf-8", "public, no-cache"},
		"/img/photo.png":          {"image/png", "public, no-cache"},
		"/fonts/site.woff2":       {"font/woff2", "public, no-cache"},
	}
	for p, want := range cases {
		rec := f.do("GET", testsite.AlphaHost, p)
		h := rec.Header()
		if h.Get("Content-Type") != want[0] || h.Get("Cache-Control") != want[1] {
			t.Errorf("%s: type=%q cache=%q", p, h.Get("Content-Type"), h.Get("Cache-Control"))
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("ETag") == "" || h.Get("Last-Modified") == "" {
			t.Errorf("%s: missing nosniff/ETag/Last-Modified", p)
		}
		if h.Get("Content-Security-Policy") != "" || h.Get("Server") != "" {
			t.Errorf("%s: unexpected CSP/Server header", p)
		}
	}
}

func TestConditionalRequestsAcrossGenerations(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	first := f.do("GET", testsite.AlphaHost, "/index.html")
	etag, lastMod := first.Header().Get("ETag"), first.Header().Get("Last-Modified")

	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "If-None-Match", etag); rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatalf("matching ETag: %d", rec.Code)
	} else if rec.Header().Get("ETag") != etag || rec.Header().Get("Cache-Control") == "" {
		t.Fatal("304 must carry ETag and Cache-Control")
	}
	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "If-None-Match", "W/"+etag); rec.Code != 304 {
		t.Fatalf("weak comparison: %d", rec.Code)
	}
	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "If-Modified-Since", lastMod); rec.Code != 304 {
		t.Fatalf("If-Modified-Since: %d", rec.Code)
	}
	br := f.do("GET", testsite.AlphaHost, "/index.html", "Accept-Encoding", "br")
	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "Accept-Encoding", "br", "If-None-Match", br.Header().Get("ETag")); rec.Code != 304 {
		t.Fatalf("encoded ETag: %d", rec.Code)
	}
	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "Accept-Encoding", "br", "If-None-Match", etag); rec.Code != 200 {
		t.Fatalf("identity ETag must not validate the br representation: %d", rec.Code)
	}

	// Publish an edited page: old validator → 200 with new content, new validator → 304.
	files := f.store.Files[testsite.Alpha]
	edited := map[string][]byte{}
	for k, v := range files {
		edited[k] = v
	}
	edited["/index.html"] = []byte("<!doctype html><title>edited</title><p>new content</p>" + strings.Repeat(" padding", 300))
	f.publish(testsite.Alpha, edited)

	rec := f.do("GET", testsite.AlphaHost, "/index.html", "If-None-Match", etag, "Accept-Encoding", "gzip")
	if rec.Code != 200 || !bytes.Contains(decode(t, rec.Header().Get("Content-Encoding"), rec.Body.Bytes()), []byte("new content")) {
		t.Fatalf("old validator after edit: %d", rec.Code)
	}
	newTag := f.do("GET", testsite.AlphaHost, "/index.html").Header().Get("ETag")
	if newTag == etag {
		t.Fatal("ETag did not change")
	}
	if rec := f.do("GET", testsite.AlphaHost, "/index.html", "If-None-Match", newTag); rec.Code != 304 {
		t.Fatalf("new validator: %d", rec.Code)
	}
}

func TestRanges(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	js := f.store.Files[testsite.Alpha]["/js/legacy.js"]
	etag := f.do("GET", testsite.AlphaHost, "/js/legacy.js").Header().Get("ETag")
	cases := []struct {
		rng, ifRange string
		code         int
		want         []byte
	}{
		{"bytes=0-99", "", 206, js[:100]},
		{"bytes=100-", "", 206, js[100:]},
		{"bytes=-50", "", 206, js[len(js)-50:]},
		{fmt.Sprintf("bytes=%d-", len(js)+10), "", 416, nil},
		{"bytes=0-9", `"different"`, 200, js},
		{"bytes=0-9", etag, 206, js[:10]},
	}
	for _, c := range cases {
		h := []string{"Range", c.rng, "Accept-Encoding", "br, gzip"}
		if c.ifRange != "" {
			h = append(h, "If-Range", c.ifRange)
		}
		rec := f.do("GET", testsite.AlphaHost, "/js/legacy.js", h...)
		if rec.Code != c.code {
			t.Errorf("%s if-range=%q: %d, want %d", c.rng, c.ifRange, rec.Code, c.code)
			continue
		}
		if rec.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s: ranges must use identity", c.rng)
		}
		if c.want != nil && !bytes.Equal(rec.Body.Bytes(), c.want) {
			t.Errorf("%s: wrong bytes", c.rng)
		}
	}
}

func TestManifestRobustness(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	mpath := filepath.Join(f.store.Dir, manifest.FileName)

	for _, bad := range []string{"", "{", `{"version":1,"sites":{},"hosts":{"x.example.com":{"site":"s_nope"}}}`} {
		os.WriteFile(mpath, []byte(bad), 0o644)
		f.srv.Reload(true)
		if rec := f.do("GET", testsite.AlphaHost, "/"); rec.Code != 200 {
			t.Fatalf("invalid manifest %q replaced good state: %d", bad, rec.Code)
		}
	}

	// A manifest pointing to a missing index generation keeps the previous generation.
	f.store.Manifest().Sites[testsite.Alpha] = manifest.Site{State: manifest.StateActive, Index: 99}
	if err := f.store.WriteManifest(); err != nil {
		t.Fatal(err)
	}
	f.srv.Reload(true)
	if rec := f.do("GET", testsite.AlphaHost, "/"); rec.Code != 200 {
		t.Fatalf("missing index generation broke the site: %d", rec.Code)
	}
	// A fresh origin (restart) with that manifest cannot load alpha → 503, others fine.
	restarted := f.newServer()
	f.srv = restarted
	if rec := f.do("GET", testsite.AlphaHost, "/"); rec.Code != 503 {
		t.Fatalf("site without a loadable index: %d", rec.Code)
	}
	if rec := f.do("GET", testsite.BetaHost, "/"); rec.Code != 200 {
		t.Fatalf("other sites must keep working: %d", rec.Code)
	}

	// No manifest at all: everything 404.
	empty := &fixture{t: t, dir: t.TempDir()}
	empty.srv = empty.newServer()
	if rec := empty.do("GET", testsite.AlphaHost, "/"); rec.Code != 404 {
		t.Fatalf("no manifest: %d", rec.Code)
	}
}

func TestRestartServesPersistedManifest(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	f.srv = f.newServer() // a new process reading only what is on disk
	if rec := f.do("GET", testsite.BetaHost, "/index.html"); rec.Code != 200 {
		t.Fatalf("restart: %d", rec.Code)
	}
}

func TestPublicPageLanguage(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	check := func(setting, accept, wantLang, wantText string, wantVary bool) {
		t.Helper()
		f.store.SetPublicLang(setting)
		f.store.WriteManifest()
		f.srv.Reload(true)
		rec := f.do("GET", testsite.OffHost, "/", "Accept-Language", accept)
		if rec.Header().Get("Content-Language") != wantLang || !strings.Contains(rec.Body.String(), wantText) {
			t.Errorf("setting=%s accept=%q: lang=%q", setting, accept, rec.Header().Get("Content-Language"))
		}
		if (rec.Header().Get("Vary") == "Accept-Language") != wantVary {
			t.Errorf("setting=%s: Vary=%q", setting, rec.Header().Get("Vary"))
		}
	}
	check("en", "tr-TR,tr;q=0.9", "en", "Service Unavailable", false)
	check("tr", "en", "tr", "Hizmet Kullanılamıyor", false)
	check("auto", "tr-TR,tr;q=0.9,en;q=0.8", "tr", "Hizmet Kullanılamıyor", true)
	check("auto", "de-DE, fr;q=0.5", "en", "Service Unavailable", true)
	check("auto", "", "en", "Service Unavailable", true)
}

// TestConcurrentServingDuringPublication checks that while generations are swapped
// repeatedly, every response is one complete, internally consistent version.
func TestConcurrentServingDuringPublication(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	ts := httptest.NewServer(f.srv.Handler())
	defer ts.Close()

	versions := map[string]bool{} // sha of every valid body
	var mu sync.Mutex
	body := func(v int) []byte {
		return []byte(fmt.Sprintf("<!doctype html><p>version %d</p>%s", v, strings.Repeat(fmt.Sprintf("<i>%d</i>", v), 2000)))
	}
	remember := func(b []byte) {
		sum := sha256.Sum256(b)
		mu.Lock()
		versions[string(sum[:])] = true
		mu.Unlock()
	}
	files := map[string][]byte{"/index.html": body(0)}
	remember(files["/index.html"])
	f.publish(testsite.Beta, files)

	var stop atomic.Bool
	var bad, total atomic.Int64
	var wg sync.WaitGroup
	client := &http.Client{Transport: &http.Transport{DisableCompression: true, MaxIdleConnsPerHost: 64}}
	for w := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			encs := []string{"br", "gzip", ""}
			for i := 0; !stop.Load(); i++ {
				req, _ := http.NewRequest("GET", ts.URL+"/index.html", nil)
				req.Host = testsite.BetaHost
				enc := encs[(w+i)%3]
				if enc != "" {
					req.Header.Set("Accept-Encoding", enc)
				}
				res, err := client.Do(req)
				if err != nil {
					bad.Add(1)
					continue
				}
				b, _ := io.ReadAll(res.Body)
				res.Body.Close()
				total.Add(1)
				plain := decode(t, res.Header.Get("Content-Encoding"), b)
				sum := sha256.Sum256(plain)
				mu.Lock()
				ok := versions[string(sum[:])]
				mu.Unlock()
				if res.StatusCode != 200 || !ok {
					bad.Add(1)
				}
			}
		}()
	}
	for v := 1; v <= 100; v++ {
		b := body(v)
		remember(b)
		if err := f.store.Publish(testsite.Beta, map[string][]byte{"/index.html": b}, nil, manifest.StateActive); err != nil {
			t.Fatal(err)
		}
		if err := f.store.WriteManifest(); err != nil {
			t.Fatal(err)
		}
		f.srv.Reload(true)
		time.Sleep(2 * time.Millisecond)
	}
	stop.Store(true)
	wg.Wait()
	if bad.Load() > 0 || total.Load() < 100 {
		t.Fatalf("%d inconsistent responses out of %d", bad.Load(), total.Load())
	}
	t.Logf("%d responses across 100 publications, all consistent", total.Load())
}

func TestLargeFileStreamsWithoutBuffering(t *testing.T) {
	if testing.Short() {
		t.Skip("large fixture")
	}
	f := newFixture(t, testsite.Options{BigFile: true})
	ts := httptest.NewServer(f.srv.Handler())
	defer ts.Close()

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	req, _ := http.NewRequest("GET", ts.URL+"/downloads/big.bin", nil)
	req.Host = testsite.AlphaHost
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := io.Copy(io.Discard, res.Body)
	res.Body.Close()
	runtime.ReadMemStats(&after)
	if n != testsite.BigFileBytes || res.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("got %d bytes, type %q", n, res.Header.Get("Content-Type"))
	}
	if grew := int64(after.TotalAlloc - before.TotalAlloc); grew > 5<<20 {
		t.Fatalf("serving 20 MiB allocated %d bytes", grew)
	}
}

func FuzzCleanPath(f *testing.F) {
	for _, s := range []string{"/", "/a/b", "/../x", "/a/%2e%2e/b", "/a//b", "/%00", "/\\x", "/a/./b/"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		req, err := http.NewRequest("GET", "http://h"+raw, nil)
		if err != nil || req.URL.Path == "" {
			return
		}
		decoded, canonical, ok := cleanPath(req)
		if !ok {
			return
		}
		for _, p := range []string{decoded, canonical} {
			for seg := range strings.SplitSeq(p, "/") {
				if seg == ".." {
					t.Fatalf("%q accepted with '..' segment (%q)", raw, p)
				}
			}
			if strings.ContainsAny(p, "\\\x00") {
				t.Fatalf("%q accepted with backslash/NUL", raw)
			}
		}
		if !strings.HasPrefix(canonical, "/") || strings.Contains(canonical, "//") {
			t.Fatalf("non-canonical %q from %q", canonical, raw)
		}
	})
}

func benchmarkRequest(b *testing.B, path string, headers ...string) {
	f := newFixture(b, testsite.Options{})
	h := f.srv.Handler()
	req := httptest.NewRequest("GET", path, nil)
	req.Host = testsite.AlphaHost
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code >= 400 {
			b.Fatal(rec.Code)
		}
	}
}

func BenchmarkIdentity200(b *testing.B) { benchmarkRequest(b, "/index.html") }

// A request with a query on a site that has rules for old addresses with a query: the query is
// sorted and looked up once before the file is served.
func BenchmarkIdentity200Query(b *testing.B) {
	benchmarkRequest(b, "/index.html?utm_source=news&utm_medium=mail&id=3")
}
func BenchmarkBrotli200(b *testing.B) {
	benchmarkRequest(b, "/index.html", "Accept-Encoding", "br, gzip")
}
func BenchmarkNotModified304(b *testing.B) {
	f := newFixture(b, testsite.Options{})
	etag := f.do("GET", testsite.AlphaHost, "/index.html", "Accept-Encoding", "br").Header().Get("ETag")
	benchmarkRequest(b, "/index.html", "Accept-Encoding", "br", "If-None-Match", etag)
}

func TestReloadAndDropCacheConcurrent(t *testing.T) {
	f := newFixture(t, testsite.Options{})
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := range 40 {
				if i%2 == 0 {
					f.srv.Reload(j%3 == 0)
				} else {
					f.srv.DropCache()
				}
			}
		}(i)
	}
	wg.Wait()
}
