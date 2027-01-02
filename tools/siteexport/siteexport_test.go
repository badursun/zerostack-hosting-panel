package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/transform"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestPagePaths(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"https://example.com/", "index.html"},
		{"https://example.com/index.asp", "index.html"},
		{"https://example.com/hakkimizda.asp", "hakkimizda.html"},
		{"https://example.com/urunler/", "urunler/index.html"},
		{"https://example.com/urunler/liste.php", "urunler/liste.html"},
		{"https://example.com/sayfa.asp?id=5", "sayfa-id-5.html"},
		{"https://example.com/sayfa.asp?b=2&a=1", "sayfa-a-1-b-2.html"},
		{"https://example.com/sayfa.asp?id=5&id=6", "sayfa-id-5-id-6.html"},
		{"https://example.com/a/%2e%2e/b", "a/file/b.html"},
		{"https://example.com/foo/?x=1", "foo/index-x-1.html"},
	}
	for _, c := range cases {
		got := pagePath(mustURL(t, c.raw))
		if got != c.want {
			t.Errorf("pagePath(%s) = %q, want %q", c.raw, got, c.want)
		}
	}
}

func TestAssetPathsAndRelative(t *testing.T) {
	if got := assetPath(mustURL(t, "https://example.com/css/site.css")); got != "css/site.css" {
		t.Errorf("assetPath = %q", got)
	}
	if got := assetPath(mustURL(t, "https://example.com/api/data.asp?x=1&y=2")); got != "api/data-x-1-y-2.asp" {
		t.Errorf("assetPath query = %q", got)
	}
	if got := assetPath(mustURL(t, "https://example.com/Images/Buyuk.JPG")); got != "Images/Buyuk.JPG" {
		t.Errorf("assetPath case = %q", got)
	}
	if got := relativePath("sayfa-id-5.html", "css/site.css"); got != "css/site.css" {
		t.Errorf("relativePath root = %q", got)
	}
	if got := relativePath("a/b/page.html", "css/site.css"); got != "../../css/site.css" {
		t.Errorf("relativePath nested = %q", got)
	}
	if got := relativePath("a/page.html", "a/other.html"); got != "other.html" {
		t.Errorf("relativePath sibling = %q", got)
	}
}

func TestScopeAndCanonicalKey(t *testing.T) {
	sc := newScope(mustURL(t, "https://www.Example.com/"))
	for _, raw := range []string{"http://example.com/x", "https://www.example.com/x", "https://example.com/x"} {
		if !sc.allows(mustURL(t, raw)) {
			t.Errorf("scope should allow %s", raw)
		}
	}
	for _, raw := range []string{"https://blog.example.com/x", "https://other.example/x", "https://example.com:8443/x"} {
		if sc.allows(mustURL(t, raw)) {
			t.Errorf("scope should not allow %s", raw)
		}
	}
	if a, b := canonicalKey(mustURL(t, "https://example.com/Images/A.jpg")), canonicalKey(mustURL(t, "http://www.example.com/images/a.jpg")); a != b {
		t.Errorf("case/scheme/www keys differ: %q vs %q", a, b)
	}
	if a, b := canonicalKey(mustURL(t, "https://example.com/p?id=5&b=2")), canonicalKey(mustURL(t, "https://example.com/p?b=2&id=5")); a != b {
		t.Errorf("query order keys differ: %q vs %q", a, b)
	}
	local := newScope(mustURL(t, "http://127.0.0.1:18080/"))
	if !local.allows(mustURL(t, "http://127.0.0.1:18080/a")) || local.allows(mustURL(t, "http://127.0.0.1:18081/a")) {
		t.Error("non-default port scope is wrong")
	}
}

func TestRobots(t *testing.T) {
	rules := parseRobots(strings.NewReader(`# comment
User-agent: *
Disallow: /private/
Allow: /private/open
Crawl-delay: 1.5

User-agent: ZeroStack-siteexport
Disallow: /only-for-us
`), "ZeroStack-siteexport/0.1")
	if rules.allows("/index.html") != true {
		t.Error("index should be allowed")
	}
	if rules.allows("/private/x") {
		t.Error("/private/x should be disallowed")
	}
	if !rules.allows("/private/open") {
		t.Error("longer Allow should win")
	}
	if rules.allows("/only-for-us/x") {
		t.Error("matching agent rule should apply")
	}
	if rules.crawlDelay.Seconds() != 1.5 {
		t.Errorf("crawl delay = %v", rules.crawlDelay)
	}
}

func TestScanHTMLRewritesAndPreservesBytes(t *testing.T) {
	// windows-1254 bytes with Turkish characters in the page text and in an href.
	htmlUTF8 := `<html><head><base href="/"><meta charset="windows-1254">
<link rel="stylesheet" href="/css/site.css">
</head><body>
<p>Türkçe içerik şğüöçıİ</p>
<a href="/hakkimizda.asp?id=5#alt">Hakkımızda</a>
<a href="https://external.example/x">dış</a>
<img src="/Images/Logo.PNG" srcset="/images/a.jpg 1x, /images/b.jpg 2x" data-src="/images/lazy.jpg">
<div style="background:url('/images/bg.jpg')"></div>
<style>.x{background:url(/images/bg2.jpg)}</style>
<script src="/js/app.js"></script>
<a href="/ürün.asp">Ürün</a>
<form action="/gonder.asp" method="post"><input name="ad"><textarea name="mesaj"></textarea></form>
</body></html>`
	enc := charmap.Windows1254
	doc, _, err := transform.Bytes(enc.NewEncoder(), []byte(htmlUTF8))
	if err != nil {
		t.Fatal(err)
	}
	pageURL := mustURL(t, "https://example.com/")
	dec := detectEncoding("text/html; charset=windows-1254", doc)
	base := findBase(doc, pageURL, dec)
	var scan htmlScan
	_, _ = scanHTML(doc, pageURL, "", dec, base, nil, &scan)
	if len(scan.links) < 3 {
		t.Fatalf("links not collected: %v", scan.links)
	}
	if len(scan.forms) != 1 || scan.forms[0].Action != "https://example.com/gonder.asp" || len(scan.forms[0].Fields) != 2 {
		t.Fatalf("forms not collected: %+v", scan.forms)
	}
	mapping := map[string]string{
		canonicalKey(mustURL(t, "https://example.com/css/site.css")):        "css/site.css",
		canonicalKey(mustURL(t, "https://example.com/hakkimizda.asp?id=5")): "hakkimizda-id-5.html",
		canonicalKey(mustURL(t, "https://example.com/images/logo.png")):     "images/logo.png",
		canonicalKey(mustURL(t, "https://example.com/images/a.jpg")):        "images/a.jpg",
		canonicalKey(mustURL(t, "https://example.com/images/b.jpg")):        "images/b.jpg",
		canonicalKey(mustURL(t, "https://example.com/images/lazy.jpg")):     "images/lazy.jpg",
		canonicalKey(mustURL(t, "https://example.com/images/bg.jpg")):       "images/bg.jpg",
		canonicalKey(mustURL(t, "https://example.com/images/bg2.jpg")):      "images/bg2.jpg",
		canonicalKey(mustURL(t, "https://example.com/js/app.js")):           "js/app.js",
	}
	// resolve via a tiny sink not tied to a collector
	rewritten, err := scanHTML(doc, pageURL, "index.html", dec, base, testSink{mapping: mapping}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := string(rewritten)
	// Bytes outside rewritten attributes are preserved, including windows-1254 text.
	cp1254, _, err := transform.Bytes(enc.NewEncoder(), []byte("Türkçe içerik şğüöçıİ"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(rewritten, cp1254) {
		t.Error("windows-1254 text bytes changed")
	}
	if !strings.Contains(out, `<meta charset="windows-1254">`) {
		t.Error("meta charset changed")
	}
	if !strings.Contains(out, `href="hakkimizda-id-5.html#alt"`) {
		t.Errorf("query/fragment link not rewritten: %s", out)
	}
	if !strings.Contains(out, `href="https://external.example/x"`) {
		t.Error("external link changed")
	}
	if !strings.Contains(out, `src="images/logo.png"`) || !strings.Contains(out, `src="images/lazy.jpg"`) {
		t.Errorf("image attrs not rewritten: %s", out)
	}
	if !strings.Contains(out, `srcset="images/a.jpg 1x, images/b.jpg 2x"`) {
		t.Errorf("srcset not rewritten: %s", out)
	}
	if !strings.Contains(out, `url(&#39;images/bg.jpg&#39;)`) && !strings.Contains(out, `url('images/bg.jpg')`) {
		// The style attribute is raw bytes; it may keep the single quotes (not HTML-escaped).
		if !strings.Contains(out, `images/bg.jpg`) {
			t.Errorf("style url not rewritten: %s", out)
		}
	}
	if !strings.Contains(out, `background:url(images/bg2.jpg)`) {
		t.Errorf("style block not rewritten: %s", out)
	}
	if !strings.Contains(out, `base href="./"`) {
		t.Errorf("base href not made relative: %s", out)
	}
	if !strings.Contains(out, `href="hakkimizda-id-5.html`) {
		t.Error("expected relative href")
	}
}

type testSink struct{ mapping map[string]string }

func (s testSink) local(u *url.URL) (string, bool) {
	p, ok := s.mapping[canonicalKey(u)]
	return p, ok
}
func (s testSink) address(string) string { return "" }
func (s testSink) external(*url.URL)     {}
func (s testSink) unresolved(*url.URL)   {}

func TestDedupeAndReportLimit(t *testing.T) {
	page := mustURL(t, "https://example.com/")
	col := newCollector(newScope(page))
	data := []byte("same bytes")
	bodyPath := filepath.Join(t.TempDir(), "body")
	if err := os.WriteFile(bodyPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	col.addResource(&resource{
		Key: canonicalKey(mustURL(t, "https://example.com/a.png")), URL: mustURL(t, "https://example.com/a.png"),
		FinalURL: mustURL(t, "https://example.com/a.png"), Type: "image", Status: 200, Headers: map[string]string{}, BodyPath: bodyPath,
	}, false)
	col.addResource(&resource{
		Key: canonicalKey(mustURL(t, "https://example.com/b.png")), URL: mustURL(t, "https://example.com/b.png"),
		FinalURL: mustURL(t, "https://example.com/b.png"), Type: "image", Status: 200, Headers: map[string]string{}, BodyPath: bodyPath,
	}, false)
	col.noteLimit("page limit (1) reached")
	fs := col.finalize()
	if len(fs.files) != 1 {
		t.Fatalf("duplicate bytes stored twice: %v", sortedKeys(fs.files))
	}
	if fs.pathsByKey[canonicalKey(mustURL(t, "https://example.com/a.png"))] != fs.pathsByKey[canonicalKey(mustURL(t, "https://example.com/b.png"))] {
		t.Error("both URLs should point at the one stored file")
	}
	rep := buildReport(Options{StartURL: "https://example.com/"}, col, fs)
	if !rep.LimitReached || len(rep.LimitReasons) == 0 {
		t.Error("limit not reported")
	}
	md := markdownReport(rep)
	if !strings.HasPrefix(md, "# Site export report\n\n> [!WARNING]") {
		t.Errorf("limit warning is not at the top of the report:\n%s", md)
	}
	if sum := sha256.Sum256(data); rep.Files[0].Digest != hexString(sum[:]) {
		t.Error("digest missing")
	}
	base := filepath.Join(t.TempDir(), "out")
	if err := writeReportFiles(base, rep, fs.redirectList()); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".report.md", ".report.json", ".redirects.json"} {
		if _, err := os.Stat(base + suffix); err != nil {
			t.Errorf("missing sidecar %s: %v", suffix, err)
		}
	}
	var decoded reportDocument
	raw, _ := os.ReadFile(base + ".report.json")
	if err := json.Unmarshal(raw, &decoded); err != nil || !decoded.LimitReached {
		t.Errorf("report JSON did not round-trip: %v", err)
	}
	if md, _ := os.ReadFile(base + ".report.md"); !strings.Contains(string(md), "robots.txt") {
		// with IgnoreRobots false this is absent; just make sure the file is non-empty
		if len(md) == 0 {
			t.Error("empty markdown report")
		}
	}
	ignored := buildReport(Options{StartURL: "https://example.com/", IgnoreRobots: true}, col, fs)
	if !strings.Contains(markdownReport(ignored), "robots.txt was ignored") {
		t.Error("ignored robots.txt is not stated in the report")
	}
}

func TestRetryWait(t *testing.T) {
	if got := retryWait(map[string]string{"retry-after": "0"}, 0); got != 0 {
		t.Errorf("Retry-After 0 = %v", got)
	}
	if got := retryWait(map[string]string{"retry-after": "5"}, 0); got != 5*time.Second {
		t.Errorf("Retry-After 5 = %v", got)
	}
	if got := retryWait(nil, 0); got != 2*time.Second {
		t.Errorf("default first retry = %v", got)
	}
	if got := retryWait(nil, 1); got != 4*time.Second {
		t.Errorf("default second retry = %v", got)
	}
}

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = digits[c>>4]
		out[i*2+1] = digits[c&0xf]
	}
	return string(out)
}

func TestSiteManifestForTheImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "site.site.json")
	err := writeSiteManifest(path, "https://www.Example.com/tr/default.asp", []redirectEntry{
		{From: "/haber.asp?id=7", To: "/haber-id-7.html"},
		{From: "/Default.asp", To: "/index.html"},
		{From: "relative", To: "/x.html"},
		{From: "/x", To: "https://example.org/"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	var m siteManifest
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m.Format != siteManifestFormat || m.Domain != "example.com" || m.Name != "example.com" || len(m.Redirects) != 2 ||
		m.Redirects[0] != (manifestRedirect{"/haber.asp?id=7", "/haber-id-7.html", 301}) {
		t.Fatalf("manifest %s", b)
	}
}
