package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

func cp1254(t *testing.T, s string) []byte {
	t.Helper()
	b, _, err := transform.Bytes(charmap.Windows1254.NewEncoder(), []byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func gzipBytes(b []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(b)
	_ = zw.Close()
	return buf.Bytes()
}

func fixtureHandler(t *testing.T) (http.Handler, *atomic.Int32) {
	t.Helper()
	page5 := cp1254(t, `<!doctype html><html><head><meta charset="windows-1254"><title>Sayfa 5</title><link rel="stylesheet" href="/css/site.css"></head><body><p>Beşinci sayfa içeriği</p><a href="?id=6">Altıncı</a> <a href="/">Ana</a></body></html>`)
	page6 := cp1254(t, `<!doctype html><html><head><meta charset="windows-1254"><title>Sayfa 6</title><link rel="stylesheet" href="/css/site.css"></head><body><p>Altıncı sayfa içeriği</p><a href="/sayfa.asp?id=5">Beşinci</a></body></html>`)
	hakkimizda := cp1254(t, `<!doctype html><html><head><meta charset="windows-1254"><title>Hakkımızda</title><link rel="stylesheet" href="/css/site.css"></head><body>
<h1>Hakkımızda şğüöçıİ</h1>
<p><a href="/">Ana sayfa</a> · <a href="/sayfa.asp?id=5">Sayfa 5</a></p>
<img src="/images/logo.png" alt="logo">
<form action="/gonder.asp" method="post"><input name="ad"><textarea name="mesaj"></textarea><select name="konu"></select></form>
</body></html>`)
	index := cp1254(t, `<!doctype html><html><head><meta charset="windows-1254"><title>Ana Sayfa</title><link rel="stylesheet" href="/css/site.css"></head><body>
<h1>Türkçe Site şğüöçıİ</h1>
<nav><a href="/hakkimizda.asp">Hakkımızda</a> <a href="/kopya.asp">Kopya</a> <a href="/sayfa.asp?id=5">Sayfa 5</a> <a href="/sayfa.asp?id=6">Sayfa 6</a> <a href="/private/gizli.asp">Gizli</a> <a href="https://external.example/kurumsal">Dış</a></nav>
<div class="menu"><button role="tab" data-tab="1" aria-selected="true">Sekme 1</button><button role="tab" data-tab="2">Sekme 2</button></div>
<div id="panel"></div>
<div class="gallery"><button type="button" id="gal">Galeri</button><a href="#g1">G1</a><div id="gallery-view"></div></div>
<img src="/images/logo.png" alt="logo"><img src="/images/dup.png" alt="dup">
<img src="/images/a.jpg" alt="a"><img src="/Images/a.jpg" alt="A">
<img src="/missing.jpg" alt="eksik">
<div class="hero">Hero</div>
<div style="height:1400px"></div>
<img data-src="/images/lazy.jpg" alt="lazy" width="20" height="20">
<script src="/js/jquery-lite.js"></script><script src="/js/app.js"></script>
</body></html>`)
	css := []byte(".hero{height:60px;background:url(../images/bg.png) no-repeat}\nbody{font-family:sans-serif}\n")
	jqueryLite := []byte(`(function(){
function ready(fn){ if(document.readyState!=='loading') fn(); else document.addEventListener('DOMContentLoaded', fn); }
function $(fn){ if(typeof fn==='function'){ ready(fn); return; } return { on: function(){} }; }
$.ajax = function(opts){ var xhr=new XMLHttpRequest(); xhr.open(opts.type||'GET', opts.url, true); xhr.onreadystatechange=function(){ if(xhr.readyState===4 && xhr.status===200 && opts.success) opts.success(xhr.responseText); }; xhr.send(null); };
window.$=window.jQuery=$;
})();`)
	appJS := []byte(`$(function(){
  document.querySelectorAll('[role="tab"]').forEach(function(tab){
    tab.addEventListener('click', function(){
      $.ajax({url:'/api/panel.asp?tab='+tab.getAttribute('data-tab'), type:'GET', success:function(text){ document.getElementById('panel').textContent=text; }});
    });
  });
  var io = new IntersectionObserver(function(entries){ entries.forEach(function(e){ if(e.isIntersecting){ var img=e.target; if(img.dataset.src){ img.src=img.dataset.src; delete img.dataset.src; } io.unobserve(img); } }); }, {rootMargin:'50px'});
  document.querySelectorAll('img[data-src]').forEach(function(img){ io.observe(img); });
  var gal=document.getElementById('gal');
  if(gal) gal.addEventListener('click', function(){ var img=document.createElement('img'); img.src='/images/gallery1.jpg'; document.getElementById('gallery-view').appendChild(img); });
});`)
	encodeJPEG := func(c color.RGBA) []byte {
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, c)
		var buf bytes.Buffer
		_ = jpeg.Encode(&buf, img, nil)
		return buf.Bytes()
	}
	logoPNG := func() []byte {
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, color.RGBA{R: 200, A: 255})
		var buf bytes.Buffer
		_ = png.Encode(&buf, img)
		return buf.Bytes()
	}()
	jpgA := encodeJPEG(color.RGBA{G: 80, A: 255})
	lazyImg := encodeJPEG(color.RGBA{B: 90, A: 255})
	galleryImg := encodeJPEG(color.RGBA{R: 20, G: 180, B: 40, A: 255})
	bgImg := encodeJPEG(color.RGBA{R: 240, G: 240, A: 255})
	service6 := atomic.Int32{}
	formHits := atomic.Int32{}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		case "/robots.txt":
			_, _ = io.WriteString(w, "User-agent: *\nDisallow: /private/\n")
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=windows-1254")
			_, _ = w.Write(index)
		case "/hakkimizda.asp", "/kopya.asp":
			w.Header().Set("Content-Type", "text/html; charset=windows-1254")
			if r.URL.Path == "/hakkimizda.asp" && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				w.Header().Set("Content-Encoding", "gzip")
				_, _ = w.Write(gzipBytes(hakkimizda))
				return
			}
			_, _ = w.Write(hakkimizda)
		case "/sayfa.asp":
			w.Header().Set("Content-Type", "text/html; charset=windows-1254")
			switch r.URL.Query().Get("id") {
			case "5":
				_, _ = w.Write(page5)
			case "6":
				if service6.Add(1) == 1 {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = io.WriteString(w, "busy")
					return
				}
				_, _ = w.Write(page6)
			default:
				http.NotFound(w, r)
			}
		case "/private/gizli.asp":
			w.Header().Set("Content-Type", "text/html; charset=windows-1254")
			_, _ = w.Write(cp1254(t, `<html><body>Gizli</body></html>`))
		case "/css/site.css":
			w.Header().Set("Content-Type", "text/css")
			_, _ = w.Write(css)
		case "/js/jquery-lite.js", "/js/app.js":
			w.Header().Set("Content-Type", "application/javascript")
			if strings.HasSuffix(r.URL.Path, "jquery-lite.js") {
				_, _ = w.Write(jqueryLite)
			} else {
				_, _ = w.Write(appJS)
			}
		case "/images/logo.png", "/images/dup.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(logoPNG)
		case "/images/a.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpgA)
		case "/Images/a.jpg":
			// The differently cased URL answers a little later, so the first spelling seen
			// for this file is /images/a.jpg on every run.
			time.Sleep(40 * time.Millisecond)
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(jpgA)
		case "/images/lazy.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(lazyImg)
		case "/images/gallery1.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(galleryImg)
		case "/images/bg.png":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(bgImg)
		case "/api/panel.asp":
			w.Header().Set("Content-Type", "text/plain; charset=windows-1254")
			_, _ = w.Write(cp1254(t, "Panel içeriği "+r.URL.Query().Get("tab")))
		case "/gonder.asp":
			formHits.Add(1)
			_, _ = io.WriteString(w, "form")
		case "/missing.jpg":
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}), &formHits
}

func findChrome(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("SITEXPORT_CHROME"); p != "" {
		return p
	}
	for _, p := range []string{
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium",
	} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("Chrome/Chromium not found; set SITEXPORT_CHROME to run the browser integration test")
	return ""
}

func TestExportFixtureSite(t *testing.T) {
	chrome := findChrome(t)
	handler, formHits := fixtureHandler(t)
	srv := httptest.NewServer(handler)
	defer srv.Close()

	opts := defaultOptions()
	opts.StartURL = srv.URL + "/"
	opts.Out = filepath.Join(t.TempDir(), "fixture.zip")
	opts.Chrome = chrome
	opts.Concurrency = 2
	opts.Delay = 10 * time.Millisecond
	opts.Timeout = 20 * time.Second
	opts.MaxPages = 60
	opts.MaxDepth = 3
	opts.UserAgent = "ZeroStack-siteexport-test/0.1"

	col, _, err := runCrawl(context.Background(), opts)
	if err != nil {
		t.Fatalf("runCrawl: %v", err)
	}
	t.Cleanup(col.cleanup)
	fs := col.finalize()
	rep := buildReport(opts, col, fs)

	file := func(p string) []byte {
		path, ok := fs.files[p]
		if !ok {
			t.Fatalf("missing file %q; files: %v", p, sortedKeys(fs.files))
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read file %q: %v", p, err)
		}
		return b
	}
	if rep.LimitReached {
		t.Fatalf("unexpected limit: %v", rep.LimitReasons)
	}

	// Stable page names, query pages, case-insensitive paths and dedupe.
	file("index.html")
	// Dynamic pages get clean addresses from their titles; the old ones redirect there.
	page5 := string(file("sayfa/sayfa-5/index.html"))
	file("sayfa/sayfa-6/index.html")
	if !strings.Contains(page5, `<link rel="canonical" href="/sayfa/sayfa-5/"></head>`) {
		t.Errorf("clean page without its canonical link:\n%s", page5)
	}
	if !strings.Contains(page5, `href="/sayfa/sayfa-6/"`) || !strings.Contains(page5, `href="/"`) {
		t.Errorf("page links not written with the new addresses:\n%s", page5)
	}
	file("css/site.css")
	file("images/lazy.jpg")
	file("images/gallery1.jpg")
	file("images/a.jpg")
	file("images/bg.png")
	if _, ok := fs.files["Images/a.jpg"]; ok {
		t.Error("case variant of a.jpg was stored separately")
	}
	panelPath, ok := fs.pathsByKey[canonicalKey(mustURL(t, srv.URL+"/api/panel.asp?tab=2"))]
	if !ok {
		t.Fatal("AJAX response not saved")
	}
	if !bytes.Equal(file(panelPath), cp1254(t, "Panel içeriği 2")) {
		t.Errorf("AJAX body = %q", file(panelPath))
	}

	// Content dedupe: logo.png and dup.png have the same bytes and one stored copy.
	logoPath, _ := fs.pathsByKey[canonicalKey(mustURL(t, srv.URL+"/images/logo.png"))]
	dupPath, _ := fs.pathsByKey[canonicalKey(mustURL(t, srv.URL+"/images/dup.png"))]
	if logoPath == "" || logoPath != dupPath {
		t.Fatalf("duplicate images saved twice: %q vs %q", logoPath, dupPath)
	}
	if len(file(logoPath)) == 0 {
		t.Fatal("logo file missing or empty")
	}
	indexHTML := string(file("index.html"))
	if strings.Count(indexHTML, `src="`+logoPath+`"`) != 2 {
		t.Errorf("both duplicate image references should point to %s:\n%s", logoPath, indexHTML)
	}
	if strings.Count(indexHTML, `src="images/a.jpg"`) != 2 {
		t.Errorf("both case variants should point to images/a.jpg:\n%s", indexHTML)
	}

	// Original server HTML bytes, not the DOM after JavaScript ran; windows-1254 preserved.
	if !bytes.Contains(file("index.html"), cp1254(t, "Türkçe Site şğüöçıİ")) {
		t.Error("windows-1254 text bytes changed")
	}
	if strings.Contains(indexHTML, "Panel içeriği") {
		t.Error("saved HTML contains text injected into the DOM, not the original server HTML")
	}

	// Links rewritten to local relative paths; redirect list for changed names/query pages.
	red := map[string]string{}
	for _, e := range fs.redirectList() {
		red[e.From] = e.To
	}
	if _, ok := red["/"]; ok {
		t.Error("root should not redirect to index.html")
	}
	hakkimizdaTarget := red["/hakkimizda.asp"]
	if hakkimizdaTarget == "" {
		t.Fatalf("missing redirect for /hakkimizda.asp: %v", red)
	}
	if red["/kopya.asp"] != hakkimizdaTarget && red["/hakkimizda.asp"] != "/kopya/" {
		t.Errorf("duplicate-content page should redirect to the same page: %v", red)
	}
	if _, ok := fs.files[strings.TrimPrefix(hakkimizdaTarget, "/")+"index.html"]; !ok {
		t.Errorf("redirect target %q is not in the ZIP", hakkimizdaTarget)
	}
	if !strings.Contains(indexHTML, `href="`+hakkimizdaTarget+`"`) {
		t.Errorf("index link to hakkimizda not rewritten to %s", hakkimizdaTarget)
	}
	if red["/sayfa.asp?id=5"] != "/sayfa/sayfa-5/" || red["/sayfa.asp?id=6"] != "/sayfa/sayfa-6/" {
		t.Errorf("query redirects = %v", red)
	}
	if !strings.Contains(indexHTML, `href="/sayfa/sayfa-5/"`) {
		t.Error("query link not rewritten")
	}
	addresses := map[string]string{}
	for _, e := range rep.Addresses {
		addresses[e.Old] = e.New
	}
	if addresses["/"] != "/" || addresses["/sayfa.asp?id=5"] != "/sayfa/sayfa-5/" {
		t.Errorf("address table = %v", rep.Addresses)
	}
	if !strings.Contains(indexHTML, `href="https://external.example/kurumsal"`) {
		t.Error("external link was changed")
	}

	// CSS url() rewritten relative to the CSS file.
	css := string(file("css/site.css"))
	if !strings.Contains(css, "url(../images/bg.png)") {
		t.Errorf("CSS url not kept/rewritten: %s", css)
	}

	// Lazy/AJAX/gallery interactions and their requests.
	if rep.Interactions < 2 {
		t.Errorf("expected tab and gallery interactions, got %d", rep.Interactions)
	}
	foundPanel := false
	for _, e := range rep.DynamicEndpoints {
		if strings.Contains(e, "/api/panel.asp?tab=2") {
			foundPanel = true
		}
	}
	if !foundPanel {
		t.Errorf("dynamic endpoints = %v", rep.DynamicEndpoints)
	}

	// Redirects, retry, robots, forms, failures and external domains in the report.
	retried := false
	for _, r := range rep.Retries {
		if strings.Contains(r.URL, "/sayfa.asp?id=6") && r.Status == 503 {
			retried = true
		}
	}
	if !retried {
		t.Errorf("503 retry not recorded: %+v", rep.Retries)
	}
	skippedPrivate := false
	for _, s := range rep.Skipped {
		if strings.Contains(s.URL, "/private/gizli.asp") && strings.Contains(s.Reason, "robots") {
			skippedPrivate = true
		}
	}
	if !skippedPrivate {
		t.Errorf("robots-disallowed page not in skipped list: %+v", rep.Skipped)
	}
	if _, ok := fs.files["private/gizli.asp"]; ok {
		t.Error("robots-disallowed page was saved")
	}
	foundForm := false
	for _, f := range rep.Forms {
		if strings.Contains(f.Action, "/gonder.asp") && f.Method == "POST" && len(f.Fields) == 3 {
			foundForm = true
		}
	}
	if !foundForm {
		t.Errorf("form not reported: %+v", rep.Forms)
	}
	foundMissing := false
	for _, f := range rep.Failures {
		if strings.Contains(f.URL, "/missing.jpg") && f.Status == 404 {
			foundMissing = true
		}
	}
	if !foundMissing {
		t.Errorf("404 image not in failures: %+v", rep.Failures)
	}
	foundExternal := false
	for _, d := range rep.ExternalDomains {
		if d.Domain == "external.example" {
			foundExternal = true
		}
	}
	if !foundExternal {
		t.Errorf("external domain not reported: %+v", rep.ExternalDomains)
	}

	// The ZIP has the unique files and is readable.
	var buf bytes.Buffer
	if err := writeZip(&buf, fs.files); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if len(zr.File) != len(fs.files) {
		t.Errorf("zip files = %d, want %d", len(zr.File), len(fs.files))
	}
	foundIndex := false
	for _, f := range zr.File {
		if f.Name == "index.html" {
			foundIndex = true
		}
	}
	if !foundIndex {
		t.Error("ZIP has no root index.html")
	}
	if formHits.Load() != 0 {
		t.Error("the form was submitted")
	}
}
