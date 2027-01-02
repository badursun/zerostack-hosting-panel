package main

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlugify(t *testing.T) {
	for in, want := range map[string]string{
		"Yeni Ürün Çıktı!":            "yeni-urun-cikti",
		"İSTANBUL ŞUBESİ":             "istanbul-subesi",
		"  Café & Crème  ":            "cafe-creme",
		"Ağaç / Işık — Göğüs":         "agac-isik-gogus",
		"2027 Fiyat Listesi (PDF)":    "2027-fiyat-listesi-pdf",
		"!!!":                         "",
		strings.Repeat("kelime ", 20): "kelime-kelime-kelime-kelime-kelime-kelime-kelime-kelime",
	} {
		if got := slugify(in); got != want {
			t.Errorf("slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommonTitleSuffix(t *testing.T) {
	titles := []string{"Haber 1 | Örnek Firma", "Haber 2 | Örnek Firma", "İletişim - Örnek Firma", "Haber 3 | Örnek Firma"}
	if got := commonTitleSuffix(titles); got != "Örnek Firma" {
		t.Fatalf("suffix = %q", got)
	}
	if got := stripTitleSuffix("Haber 1 | Örnek Firma", "Örnek Firma"); got != "Haber 1" {
		t.Fatalf("strip = %q", got)
	}
	if got := commonTitleSuffix([]string{"A | X", "B | Y", "C"}); got != "" {
		t.Fatalf("no shared suffix, got %q", got)
	}
}

func TestStaticPlanKeepsAddresses(t *testing.T) {
	for raw, want := range map[string]pagePlan{
		"https://example.com/":             {"index.html", "/"},
		"https://example.com/a.htm":        {"a.htm", "/a.htm"},
		"https://example.com/b/c.html":     {"b/c.html", "/b/c.html"},
		"https://example.com/about":        {"about.html", "/about"},
		"https://example.com/about/":       {"about/index.html", "/about/"},
		"https://example.com/Kurumsal.HTM": {"Kurumsal.HTM", "/Kurumsal.HTM"},
	} {
		got, ok := staticPlan(mustURL(t, raw))
		if !ok || got != want {
			t.Errorf("staticPlan(%s) = %+v %v, want %+v", raw, got, ok, want)
		}
	}
	if _, ok := staticPlan(mustURL(t, "https://example.com/x.shtml")); ok {
		t.Error("other extensions keep the older naming")
	}
}

func TestDynamicPagesAndTracking(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://example.com/haber.asp":               true,
		"https://example.com/about.html?lang=en":      true,
		"https://example.com/about.html?utm_source=x": false,
		"https://example.com/about?fbclid=1&gclid=2":  false,
		"https://example.com/urun.PHP":                true,
		"https://example.com/iletisim/":               false,
	} {
		if got := isDynamicPage(mustURL(t, raw)); got != want {
			t.Errorf("isDynamicPage(%s) = %v", raw, got)
		}
	}
	a := canonicalKey(mustURL(t, "https://example.com/haber.asp?id=1&utm_source=mail&UTM_medium=x"))
	if b := canonicalKey(mustURL(t, "https://example.com/haber.asp?id=1")); a != b {
		t.Errorf("tracking parameters make another page: %q vs %q", a, b)
	}
}

func TestPlanDynamic(t *testing.T) {
	page := func(raw, title string) dynamicPage {
		u, _ := url.Parse(raw)
		return dynamicPage{key: canonicalKey(u), url: u, title: title}
	}
	pages := []dynamicPage{
		page("https://example.com/haber.asp?id=1", "Yeni Ürün Çıktı | Örnek Firma"),
		page("https://example.com/haber.asp?id=2", "Fuar Günleri | Örnek Firma"),
		page("https://example.com/haber.asp?id=3", "Aynı Başlık | Örnek Firma"),
		page("https://example.com/haber.asp?id=4", "Aynı Başlık | Örnek Firma"),
		page("https://example.com/haber.asp?id=5", ""),
		page("https://example.com/urun.asp?kat=5&sayfa=2", "Ürünler | Örnek Firma"),
		page("https://example.com/iletisim.asp", "İletişim | Örnek Firma"),
		page("https://example.com/default.asp", "Ana Sayfa | Örnek Firma"),
		page("https://example.com/urunler/detay.php?id=9", "Vana | Örnek Firma"),
		page("https://example.com/yeni.asp?id=1", "Aynı"),
		page("https://example.com/yeni.asp?id=2", "Aynı!"),
	}
	want := map[string]string{
		"https://example.com/haber.asp?id=1":         "/haber/yeni-urun-cikti/",
		"https://example.com/haber.asp?id=2":         "/haber/fuar-gunleri/",
		"https://example.com/haber.asp?id=3":         "/haber/id-3/",
		"https://example.com/haber.asp?id=4":         "/haber/id-4/",
		"https://example.com/haber.asp?id=5":         "/haber/id-5/",
		"https://example.com/urun.asp?kat=5&sayfa=2": "/urun/kat-5/sayfa-2/",
		"https://example.com/iletisim.asp":           "/iletisim/",
		"https://example.com/default.asp":            "/default/",
		"https://example.com/urunler/detay.php?id=9": "/urunler/detay/vana/",
		"https://example.com/yeni.asp?id=1":          "/yeni/id-1/",
		"https://example.com/yeni.asp?id=2":          "/yeni/id-2/",
	}
	check := func(pages []dynamicPage) {
		t.Helper()
		got := planDynamic(pages, map[string]bool{"index.html": true})
		for raw, addr := range want {
			plan := got[canonicalKey(mustURL(t, raw))]
			if plan.address != addr || plan.file != strings.TrimPrefix(addr, "/")+"index.html" {
				t.Errorf("%s -> %+v, want %s", raw, plan, addr)
			}
		}
	}
	check(append([]dynamicPage(nil), pages...))
	// Same input in another order: the same addresses.
	reversed := make([]dynamicPage, len(pages))
	for i, p := range pages {
		reversed[len(pages)-1-i] = p
	}
	check(reversed)

	// Without a start page of its own, /default.asp is the root; a taken name gets a number.
	got := planDynamic([]dynamicPage{page("https://example.com/default.asp", "x")}, map[string]bool{})
	if p := got[canonicalKey(mustURL(t, "https://example.com/default.asp"))]; p.address != "/" {
		t.Errorf("default.asp = %+v", p)
	}
	got = planDynamic([]dynamicPage{page("https://example.com/haber.asp?id=1", "Fuar")}, map[string]bool{"haber/fuar/index.html": true})
	if p := got[canonicalKey(mustURL(t, "https://example.com/haber.asp?id=1"))]; p.address != "/haber/fuar-2/" {
		t.Errorf("collision = %+v", p)
	}
}

func TestPageTitle(t *testing.T) {
	doc := cp1254(t, `<html><head><meta charset="windows-1254"><title>
		Şirket &amp; Ürünler </title></head></html>`)
	if got := pageTitle(doc, "text/html"); got != "Şirket & Ürünler" {
		t.Errorf("title = %q", got)
	}
	if got := pageTitle([]byte(`<html><title></title><body><h1>Ana <b>Başlık</b></h1>`), "text/html; charset=utf-8"); got != "Ana Başlık" {
		t.Errorf("h1 = %q", got)
	}
	if got := pageTitle([]byte(`<meta property="og:title" content="Paylaşım">`), "text/html; charset=utf-8"); got != "Paylaşım" {
		t.Errorf("og:title = %q", got)
	}
}

func TestURLMap(t *testing.T) {
	m, err := loadURLMap(strings.NewReader("old,new\n# comment\n/haber.asp?id=1,/haberler/ilk/\n/HABER.asp?id=2, /son.html\n/x.asp,/x\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m[canonicalKey(mustURL(t, "https://example.com/haber.asp?id=1"))] != "/haberler/ilk/" ||
		m[canonicalKey(mustURL(t, "https://example.com/haber.asp?id=2"))] != "/son.html" ||
		m[canonicalKey(mustURL(t, "https://example.com/x.asp"))] != "/x" {
		t.Fatalf("map = %v", m)
	}
	for _, bad := range []string{"/a.asp,haber/\n", "a.asp,/b/\n", "/a.asp,/b/../c/\n", "/a.asp,/b c/\n", "/a.asp,/b.php\n", "/a.asp,/b?x=1\n"} {
		if _, err := loadURLMap(strings.NewReader(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for addr, want := range map[string]pagePlan{"/": {"index.html", "/"}, "/a/b/": {"a/b/index.html", "/a/b/"}, "/c": {"c.html", "/c"}, "/d.htm": {"d.htm", "/d.htm"}} {
		if got, err := planForAddress(addr); err != nil || got != want {
			t.Errorf("planForAddress(%q) = %+v %v", addr, got, err)
		}
	}
}

func TestEnsureCanonicalAndOgURL(t *testing.T) {
	doc := []byte(`<html><head><title>x</title></HEAD><body></body></html>`)
	if got := string(ensureCanonical(doc, "/haber/x/")); got != `<html><head><title>x</title><link rel="canonical" href="/haber/x/"></HEAD><body></body></html>` {
		t.Errorf("canonical = %s", got)
	}
	has := []byte(`<head><link href="/a" rel=canonical></head>`)
	if got := ensureCanonical(has, "/b"); string(got) != string(has) {
		t.Errorf("existing canonical changed: %s", got)
	}

	page := mustURL(t, "https://www.example.com/haber.asp?id=1")
	sink := addrSink{paths: map[string]string{canonicalKey(page): "haber/x/index.html"}, addrs: map[string]string{"haber/x/index.html": "/haber/x/"}}
	in := []byte(`<head><meta property="og:url" content="https://www.example.com/haber.asp?id=1"><link rel="canonical" href="/haber.asp?id=1"><a href="haber.asp?id=1#top">x</a></head>`)
	out, err := scanHTML(in, page, "haber/x/index.html", nil, page, sink, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := `<head><meta property="og:url" content="https://www.example.com/haber/x/"><link rel="canonical" href="/haber/x/"><a href="/haber/x/#top">x</a></head>`
	if string(out) != want {
		t.Errorf("rewritten:\n%s\nwant\n%s", out, want)
	}
}

type addrSink struct{ paths, addrs map[string]string }

func (s addrSink) local(u *url.URL) (string, bool) {
	p, ok := s.paths[canonicalKey(u)]
	return p, ok
}
func (s addrSink) address(file string) string { return s.addrs[file] }
func (s addrSink) external(*url.URL)          {}
func (s addrSink) unresolved(*url.URL)        {}

// finalize with the flags: a kept .htm name, a clean dynamic address, -url-map and -keep-dynamic.
func TestFinalizeURLPolicy(t *testing.T) {
	build := func(policy urlPolicy) *finalStore {
		t.Helper()
		col := newCollector(newScope(mustURL(t, "https://example.com/")))
		dir := t.TempDir()
		for i, p := range []struct{ raw, title string }{
			{"https://example.com/", "Ana"}, {"https://example.com/kurumsal.htm", "Kurumsal"},
			{"https://example.com/about", "About"}, {"https://example.com/haber.asp?id=7", "Fuar Günleri"},
		} {
			u := mustURL(t, p.raw)
			body := filepath.Join(dir, fmt.Sprint(i))
			html := `<html><head><meta charset="utf-8"><title>` + p.title + `</title></head><body><a href="/haber.asp?id=7">h</a><a href="/kurumsal.htm">k</a></body></html>`
			if err := os.WriteFile(body, []byte(html), 0o600); err != nil {
				t.Fatal(err)
			}
			col.addResource(&resource{Key: canonicalKey(u), URL: u, FinalURL: u, Type: "document", Status: 200,
				Headers: map[string]string{"content-type": "text/html; charset=utf-8"}, BodyPath: body, IsMainDoc: true, Order: i}, false)
			col.addPage(pageResult{RequestedURL: p.raw, FinalURL: p.raw, FinalKey: canonicalKey(u), RequestedKey: canonicalKey(u), Status: 200})
		}
		col.urls = policy
		t.Cleanup(col.cleanup)
		return col.finalize()
	}
	read := func(fs *finalStore, file string) string {
		t.Helper()
		b, err := os.ReadFile(fs.files[file])
		if err != nil {
			t.Fatalf("%s: %v (files %v)", file, err, sortedKeys(fs.files))
		}
		return string(b)
	}

	fs := build(urlPolicy{})
	red := map[string]string{}
	for _, e := range fs.redirectList() {
		red[e.From] = e.To
	}
	if len(red) != 1 || red["/haber.asp?id=7"] != "/haber/fuar-gunleri/" {
		t.Errorf("redirects = %v", red)
	}
	if home := read(fs, "index.html"); !strings.Contains(home, `href="/haber/fuar-gunleri/"`) || !strings.Contains(home, `href="/kurumsal.htm"`) {
		t.Errorf("links: %s", home)
	}
	if about := read(fs, "about.html"); !strings.Contains(about, `<link rel="canonical" href="/about">`) {
		t.Errorf("about without canonical /about: %s", about)
	}
	if k := read(fs, "kurumsal.htm"); strings.Contains(k, "canonical") {
		t.Errorf("a page at its own file name needs no canonical: %s", k)
	}

	fs = build(urlPolicy{overrides: map[string]string{canonicalKey(mustURL(t, "https://example.com/haber.asp?id=7")): "/haberler/fuar/"}})
	if _, ok := fs.files["haberler/fuar/index.html"]; !ok {
		t.Errorf("-url-map not used: %v", sortedKeys(fs.files))
	}

	fs = build(urlPolicy{keepDynamic: true})
	if _, ok := fs.files["haber-id-7.html"]; !ok {
		t.Errorf("-keep-dynamic: %v", sortedKeys(fs.files))
	}
	if home := read(fs, "index.html"); !strings.Contains(home, `href="/haber-id-7.html"`) {
		t.Errorf("-keep-dynamic link: %s", home)
	}
}
