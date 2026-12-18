package control

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/loadtest"
	originpkg "github.com/badursun/zerostack-hosting-panel/internal/origin"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func perfPNG(t *testing.T, w, h int, noise bool) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	if noise {
		rnd := rand.New(rand.NewSource(42))
		rnd.Read(img.Pix)
		for i := 3; i < len(img.Pix); i += 4 {
			img.Pix[i] = 255
		}
	} else {
		for i := 0; i < len(img.Pix); i++ {
			img.Pix[i] = 255
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func perfWebPHeader(w, h int) string {
	b := make([]byte, 30)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], 22)
	copy(b[8:12], "WEBP")
	copy(b[12:16], "VP8X")
	binary.LittleEndian.PutUint32(b[16:20], 10)
	b[20] = 0
	w1 := uint32(w - 1)
	h1 := uint32(h - 1)
	b[24], b[25], b[26] = byte(w1), byte(w1>>8), byte(w1>>16)
	b[27], b[28], b[29] = byte(h1), byte(h1>>8), byte(h1>>16)
	return string(b)
}

func randomText(n int) string {
	buf := make([]byte, n)
	rand.New(rand.NewSource(7)).Read(buf)
	return string(buf)
}

func createZipSite(t *testing.T, e *env, cookie *http.Cookie, csrf, name, domain string, files map[string]string) string {
	t.Helper()
	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": name, "domain": domain, "expires_on": "2030-01-01"}, zipBytes(t, files))
	if rec.Code != 201 {
		t.Fatalf("create site: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Site struct{ ID string } `json:"site"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Site.ID
}

func runPerfPost(t *testing.T, e *env, cookie *http.Cookie, csrf, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	return e.do(req{method: "POST", path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
}

func getPerformance(t *testing.T, e *env, cookie *http.Cookie, siteID string) performanceView {
	t.Helper()
	rec, m := auditGet(t, e, cookie, "/api/sites/"+siteID+"/performance")
	if rec.Code != 200 {
		t.Fatalf("performance: %d %s", rec.Code, rec.Body.String())
	}
	raw, _ := json.Marshal(m)
	var v performanceView
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPerfAnalyzeFixture(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	indexHTML := `<!doctype html><html><head><title>x</title></head><body>
<script src="/assets/app.1234abcd.js"></script>
<link rel="stylesheet" href="/assets/style.css">
<img src="/missing.png">
<a href="old.asp">old</a>
<a href="moved.asp">moved</a>
<a href="http://old.example.com/legacy/x.asp">legacy</a>
<a href="https://external.example.org/x">ext</a>
<a href="https://fixture.example.com/self">self</a>
` + strings.Repeat("<!-- padding for a compressible page -->\n", 80) + `
</body></html>`
	files := map[string]string{
		"index.html":             indexHTML,
		"about.html":             `<!doctype html><html><head><meta charset="utf-8"><title>a</title></head><body>about</body></html>`,
		"assets/app.1234abcd.js": strings.Repeat("console.log('app');\n", 400),
		"assets/style.css":       strings.Repeat("body{margin:0;color:#111}\n", 200),
		"small.txt":              "hello",
		"random.txt":             randomText(4096),
		"big.txt":                randomText(1<<20 + 1000), // > 1 MiB, not compressible
		"images/wide.png":        perfPNG(t, 3000, 10, false),
		"images/large.png":       perfPNG(t, 500, 500, true), // > 300 KiB
		"images/wide.webp":       perfWebPHeader(3000, 10),
	}
	siteID := createZipSite(t, e, cookie, csrf, "Perf Fixture", "fixture.example.com", files)
	if err := e.s.pub.SetRedirects(ctx, siteID, []content.Redirect{{From: "/moved.asp", To: "/index.html", Code: 301}}, false); err != nil {
		t.Fatal(err)
	}

	// Missing site is a 404 for every endpoint.
	if rec := runPerfPost(t, e, cookie, csrf, "/api/sites/s_missing/analyze", ""); rec.Code != 404 {
		t.Fatalf("analyze missing: %d", rec.Code)
	}
	rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/analyze", "")
	if rec.Code != 202 || !strings.Contains(rec.Body.String(), "queued") {
		t.Fatalf("analyze: %d %s", rec.Code, rec.Body.String())
	}
	if v := getPerformance(t, e, cookie, siteID); !v.Pending["analyze"] || v.Analysis != nil {
		t.Fatalf("pending before run: %+v", v)
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v := getPerformance(t, e, cookie, siteID)
	if v.Analysis == nil || v.Analysis.AnalyzedAt == 0 || v.Pending["analyze"] {
		t.Fatalf("analysis not stored: %+v", v)
	}
	a := v.Analysis.Result
	if a.Files != len(files) {
		t.Fatalf("files: got %d want %d", a.Files, len(files))
	}
	if a.SourceBytes <= 0 || a.TransferBytes >= a.SourceBytes || a.SavingsBytes != a.SourceBytes-a.TransferBytes {
		t.Fatalf("size stats: %+v", a)
	}
	if a.ImmutableFiles < 1 || a.RevalidateFiles < 1 {
		t.Fatalf("cache classes: %+v", a)
	}
	findIssue := func(name, reason string) bool {
		for _, it := range a.CompressibleNoDerivs {
			if it.Path == "/"+name && it.Reason == reason {
				return true
			}
		}
		return false
	}
	if !findIssue("small.txt", "too_small") || !findIssue("random.txt", "not_smaller") {
		t.Fatalf("compressible issues: %+v", a.CompressibleNoDerivs)
	}
	hasAsset := func(pth string) bool {
		for _, x := range a.UnfingerprintedAssets {
			if x.Path == pth {
				return true
			}
		}
		return false
	}
	if !hasAsset("/assets/style.css") || hasAsset("/assets/app.1234abcd.js") {
		t.Fatalf("unfingerprinted assets: %+v", a.UnfingerprintedAssets)
	}
	hasLarge := func(list []publish.AssetRef, pth string) bool {
		for _, x := range list {
			if x.Path == pth {
				return true
			}
		}
		return false
	}
	if !hasLarge(a.LargeFiles, "/big.txt") {
		t.Fatalf("large files: %+v", a.LargeFiles)
	}
	if !hasLarge(a.LargeImages, "/images/large.png") {
		t.Fatalf("large images: %+v", a.LargeImages)
	}
	ov := map[string]publish.ImageAsset{}
	for _, im := range a.OversizedImages {
		ov[im.Path] = im
	}
	if ov["/images/wide.png"].Width != 3000 || ov["/images/wide.png"].Height != 10 ||
		ov["/images/wide.webp"].Width != 3000 || ov["/images/wide.webp"].Height != 10 {
		t.Fatalf("oversized images: %+v", a.OversizedImages)
	}
	hasMissing := func(target string) bool {
		for _, m := range a.MissingReferences {
			if m.From == "/index.html" && m.Target == target {
				return true
			}
		}
		return false
	}
	if !hasMissing("/missing.png") || !hasMissing("old.asp") || hasMissing("moved.asp") {
		t.Fatalf("missing refs: %+v", a.MissingReferences)
	}
	if len(a.MissingCharset) != 1 || a.MissingCharset[0] != "/index.html" {
		t.Fatalf("missing charset: %v", a.MissingCharset)
	}
	if len(a.MixedContent) != 1 || a.MixedContent[0].URL != "http://old.example.com/legacy/x.asp" {
		t.Fatalf("mixed content: %+v", a.MixedContent)
	}
	var sawOld, sawSelf bool
	for _, l := range a.AbsoluteLinks {
		if l.URL == "http://old.example.com/legacy/x.asp" && !l.Self && l.Host == "old.example.com" {
			sawOld = true
		}
		if l.URL == "https://fixture.example.com/self" && l.Self {
			sawSelf = true
		}
	}
	if !sawOld || !sawSelf {
		t.Fatalf("absolute links: %+v", a.AbsoluteLinks)
	}
	if len(a.ASPLinks) != 1 || a.ASPLinks[0].Target != "old.asp" || a.ASPLinks[0].Path != "/old.asp" {
		t.Fatalf("asp links: %+v", a.ASPLinks)
	}
}

func TestPerfOptimizeKeepsSourceAndImprovesDerivatives(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	files := map[string]string{
		"index.html":             "<!doctype html><html><head><title>o</title></head><body>" + strings.Repeat("content ", 400) + "</body></html>",
		"assets/app.1234abcd.js": strings.Repeat("function f(){return 42}\n", 500),
		"assets/style.css":       strings.Repeat(".a{color:red}\n", 500),
	}
	siteID := createZipSite(t, e, cookie, csrf, "Opt", "opt.example.com", files)
	siteBefore, err := e.s.pub.Get(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	ixBefore, genBefore, err := e.s.pub.CurrentIndex(ctx, siteID)
	if err != nil {
		t.Fatal(err)
	}
	// A stale derivative file that no generation references is collected by Optimize.
	derivedDir := filepath.Join(e.s.pub.Store().SiteRoot(siteID), "derived")
	stale := filepath.Join(derivedDir, strings.Repeat("0", 64)+".br")
	if err := os.WriteFile(stale, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(stale, old, old)

	rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/optimize", "")
	if rec.Code != 202 {
		t.Fatalf("optimize: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v := getPerformance(t, e, cookie, siteID)
	if v.Optimization == nil {
		t.Fatalf("optimize result missing: %+v", v)
	}
	res := v.Optimization.Result
	if res.Generation != genBefore+1 || res.Fingerprint != publish.Fingerprint(ixBefore.Files) {
		t.Fatalf("optimize result: %+v", res)
	}
	if res.BrotliQuality != publish.OptimizeBrotliQuality || res.AfterTransferBytes > res.BeforeTransferBytes {
		t.Fatalf("derivative sizes not improved: %+v", res)
	}
	siteAfter, err := e.s.pub.Get(ctx, siteID)
	if err != nil || siteAfter.Fingerprint != siteBefore.Fingerprint {
		t.Fatalf("source fingerprint changed: before=%s after=%s err=%v", siteBefore.Fingerprint, siteAfter.Fingerprint, err)
	}
	var reason string
	_ = e.s.db.R.QueryRow(`SELECT reason FROM publications WHERE site_id = ? ORDER BY generation DESC LIMIT 1`, siteID).Scan(&reason)
	if reason != "optimize" {
		t.Fatalf("release reason: %q", reason)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale derivative not collected: %v", err)
	}
	// Source object bytes are still there.
	reader, err := content.OpenReader(e.s.pub.Store().Root)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for pth, e0 := range ixBefore.Files {
		f, err := reader.OpenObject(siteID, e0)
		if err != nil {
			t.Fatalf("source object missing for %s: %v", pth, err)
		}
		f.Close()
	}
}

func startTestOrigin(t *testing.T, e *env) (*httptest.Server, *httptest.Server) {
	t.Helper()
	ocfg := *e.s.cfg
	ocfg.OriginReload = time.Second
	ocfg.OriginAccessLogSample = 0
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	osrv, err := originpkg.New(&ocfg, log)
	if err != nil {
		t.Fatal(err)
	}
	osrv.Reload(true)
	upstream := httptest.NewServer(osrv.Handler())
	admin := httptest.NewServer(osrv.AdminHandler())
	t.Cleanup(upstream.Close)
	t.Cleanup(admin.Close)
	e.s.cfg.OriginUpstream = upstream.URL
	e.s.cfg.OriginAdminURL = admin.URL
	return upstream, admin
}

func TestPerfLoadtestRealOriginAndCaps(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.OriginReload = time.Second })
	cookie, csrf := e.login()
	ctx := context.Background()
	bigHTML := `<!doctype html><html><head><meta charset="utf-8"><title>load</title></head><body>` + strings.Repeat("hello world ", 400) + `</body></html>`
	js := strings.Repeat("console.log('load');\n", 400)
	siteID := createZipSite(t, e, cookie, csrf, "Load", "loadtest.invalid", map[string]string{
		"index.html": bigHTML, "assets/app.1234abcd.js": js,
	})
	// Never resolves the site domain: requests go to the local origin upstream with Host.
	upstream, admin := startTestOrigin(t, e)
	if strings.Contains(upstream.URL, "loadtest.invalid") || strings.Contains(admin.URL, "loadtest.invalid") {
		t.Fatal("origin test url unexpected")
	}

	// Limits and presets are validated before anything is queued.
	for _, tc := range []struct {
		body string
		code string
	}{
		{`{"preset":"nope"}`, "loadtest.invalid_preset"},
		{`{"preset":"light","requests":10001}`, "loadtest.limits"},
		{`{"preset":"light","concurrency":101}`, "loadtest.limits"},
		{`{"preset":"light","max_seconds":31}`, "loadtest.limits"},
		{`{"preset":"light","requests":-5}`, "loadtest.limits"},
	} {
		rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/loadtest", tc.body)
		if rec.Code != 422 || errCode(t, rec) != tc.code {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ?`, JobLoadtest).Scan(&n)
	if n != 0 {
		t.Fatalf("invalid requests queued %d jobs", n)
	}

	rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/loadtest", `{"preset":"light","requests":60,"concurrency":4,"max_seconds":10}`)
	if rec.Code != 202 {
		t.Fatalf("loadtest: %d %s", rec.Code, rec.Body.String())
	}
	// One test at a time globally.
	other := createZipSite(t, e, cookie, csrf, "Other", "other-loadtest.invalid", map[string]string{"index.html": bigHTML})
	if rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+other+"/loadtest", `{"preset":"light","requests":10,"concurrency":2}`); rec.Code != 409 || errCode(t, rec) != "loadtest.busy" {
		t.Fatalf("busy: %d %s", rec.Code, rec.Body.String())
	}
	if v := getPerformance(t, e, cookie, siteID); v.Loadtest == nil || v.Loadtest.State != "queued" || !v.Pending["loadtest"] {
		t.Fatalf("queued view: %+v", v)
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v := getPerformance(t, e, cookie, siteID)
	if v.Loadtest == nil || v.Loadtest.State != "done" || v.Loadtest.Result == nil || v.Pending["loadtest"] {
		t.Fatalf("finished view: %+v", v.Loadtest)
	}
	res := v.Loadtest.Result
	if res.Overall.Count != 60 || res.TimedOut {
		t.Fatalf("count/timedout: %+v", res)
	}
	if !res.CacheDropped || !res.Origin.Available || res.Origin.RSSEnd <= 0 || res.Origin.CPUSeconds < 0 {
		t.Fatalf("origin stats: dropped=%v origin=%+v", res.CacheDropped, res.Origin)
	}
	if res.Cold.Count < 1 || res.Warm.Count < 1 || res.Conditional.Count < 1 {
		t.Fatalf("phase counts: cold=%d warm=%d cond=%d", res.Cold.Count, res.Warm.Count, res.Conditional.Count)
	}
	if res.Overall.Count != res.Cold.Count+res.Warm.Count+res.Conditional.Count {
		t.Fatalf("overall count mismatch: %+v", res.Overall)
	}
	// Real origin responses: 200 for normal, 304 for conditional, br/gzip/identity mix.
	if res.Overall.Status200 == 0 || res.Overall.Status304 == 0 || res.Overall.StatusOther != 0 {
		t.Fatalf("statuses: %+v", res.Overall)
	}
	if res.Conditional.Status304 == 0 {
		t.Fatalf("conditional row not 304: %+v", res.Conditional)
	}
	if res.Overall.Encodings["br"] == 0 || res.Overall.Encodings["gzip"] == 0 || res.Overall.Encodings["identity"] == 0 {
		t.Fatalf("encodings: %+v", res.Overall.Encodings)
	}
	if res.Overall.BytesTransferred <= 0 || res.Overall.ThroughputRPS <= 0 || res.Overall.P95MS <= 0 {
		t.Fatalf("metrics: %+v", res.Overall)
	}
	if res.Note == "" || res.PathCount != 2 {
		t.Fatalf("note/paths: %q %d", res.Note, res.PathCount)
	}

	// Per-site minimum interval of one minute.
	rec = runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/loadtest", `{"preset":"light","requests":10,"concurrency":2}`)
	if rec.Code != 429 || errCode(t, rec) != "loadtest.too_soon" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("too soon: %d %s headers=%v", rec.Code, rec.Body.String(), rec.Header())
	}
	// Age the last run and a new run is accepted.
	if _, err := e.s.db.W.Exec(`UPDATE site_loadtests SET started_at = started_at - 120000 WHERE site_id = ?`, siteID); err != nil {
		t.Fatal(err)
	}
	if rec := runPerfPost(t, e, cookie, csrf, "/api/sites/"+siteID+"/loadtest", `{"preset":"light","requests":10,"concurrency":2}`); rec.Code != 202 {
		t.Fatalf("after minute: %d %s", rec.Code, rec.Body.String())
	}
	_ = loadtest.MaxRequests
}

var _ = sync.Mutex{}
