package main

import (
	"encoding/csv"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// The URL policy: a static-looking address keeps its exact path, a dynamic one (a server
// script or a page with a query) gets a clean address such as /haber/some-title/ and the old
// address a 301 to it. Internal links, canonical and og:url are written with the new address.

// urlPolicy holds the flags that change page addresses.
type urlPolicy struct {
	keepDynamic bool              // keep today's x-id-1.html names for dynamic pages
	overrides   map[string]string // canonical key of an old address -> new address, from -url-map
}

// pagePlan is where one page ends up: the file in the ZIP and the address visitors use.
type pagePlan struct {
	file    string // e.g. "haber/yeni-urun/index.html"
	address string // e.g. "/haber/yeni-urun/"
}

// isTracking reports query parameters that do not make another page.
func isTracking(key string) bool {
	k := strings.ToLower(key)
	return strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "gclid"
}

// withoutTracking drops tracking parameters from a raw query.
func withoutTracking(raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "&")
	out := parts[:0]
	for _, p := range parts {
		k, _, _ := strings.Cut(p, "=")
		if k, err := url.QueryUnescape(k); err == nil && isTracking(k) {
			continue
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "&")
}

func isScriptExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".asp", ".aspx", ".php", ".jsp", ".jspx", ".cfm":
		return true
	}
	return false
}

// isDynamicPage: a server script or a page with a query string.
func isDynamicPage(u *url.URL) bool {
	return isScriptExtension(pathExt(cleanPath(u.EscapedPath()))) || withoutTracking(u.RawQuery) != ""
}

// staticPlan keeps a static-looking address exactly: /a.htm stays a.htm, /about/ is
// about/index.html, /about is about.html and answered at /about by the origin. ok is false
// for other extensions (those keep the older .html naming and a redirect).
func staticPlan(u *url.URL) (pagePlan, bool) {
	escaped := cleanPath(u.EscapedPath())
	if escaped == "/" {
		return pagePlan{file: "index.html", address: "/"}, true
	}
	safe := safePath(escaped)
	if strings.HasSuffix(escaped, "/") {
		if safe == "" {
			return pagePlan{file: "index.html", address: "/"}, true
		}
		return pagePlan{file: safe + "/index.html", address: "/" + safe + "/"}, true
	}
	switch strings.ToLower(path.Ext(safe)) {
	case ".html", ".htm":
		return pagePlan{file: safe, address: "/" + safe}, true
	case "":
		return pagePlan{file: safe + ".html", address: "/" + safe}, true
	}
	return pagePlan{}, false
}

// planForFile gives the address of a file: a folder index is answered at the folder, an
// extensionless page (wasExtensionless) without .html.
func planForFile(file string, wasExtensionless bool) pagePlan {
	switch {
	case file == "index.html":
		return pagePlan{file: file, address: "/"}
	case strings.HasSuffix(file, "/index.html"):
		return pagePlan{file: file, address: "/" + strings.TrimSuffix(file, "index.html")}
	case wasExtensionless && strings.HasSuffix(file, ".html"):
		return pagePlan{file: file, address: "/" + strings.TrimSuffix(file, ".html")}
	}
	return pagePlan{file: file, address: "/" + file}
}

// planForAddress turns an address from -url-map into its file.
func planForAddress(addr string) (pagePlan, error) {
	if !strings.HasPrefix(addr, "/") || strings.ContainsAny(addr, "?#\\") {
		return pagePlan{}, fmt.Errorf("new address %q must be a path that starts with /", addr)
	}
	trimmed := strings.Trim(addr, "/")
	if trimmed != "" && safePath("/"+trimmed) != trimmed {
		return pagePlan{}, fmt.Errorf("new address %q: use ASCII letters, digits, '-', '_' and '.' only", addr)
	}
	switch {
	case trimmed == "":
		return pagePlan{file: "index.html", address: "/"}, nil
	case strings.HasSuffix(addr, "/"):
		return pagePlan{file: trimmed + "/index.html", address: "/" + trimmed + "/"}, nil
	}
	switch strings.ToLower(path.Ext(trimmed)) {
	case ".html", ".htm":
		return pagePlan{file: trimmed, address: "/" + trimmed}, nil
	case "":
		return pagePlan{file: trimmed + ".html", address: "/" + trimmed}, nil
	}
	return pagePlan{}, fmt.Errorf("new address %q: end it with /, .html or no extension", addr)
}

// loadURLMap reads "old,new" lines (the report's urls.csv format; a header line and lines
// starting with # are skipped).
func loadURLMap(r io.Reader) (map[string]string, error) {
	cr := csv.NewReader(r)
	cr.Comment = '#'
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	out := map[string]string{}
	for line := 1; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 2 || (line == 1 && strings.EqualFold(rec[0], "old")) {
			continue
		}
		old, addr := strings.TrimSpace(rec[0]), strings.TrimSpace(rec[1])
		if old == "" || addr == "" {
			continue
		}
		u, err := url.Parse(old)
		if err != nil || !strings.HasPrefix(u.Path, "/") {
			return nil, fmt.Errorf("line %d: old address %q must start with /", line, old)
		}
		if _, err := planForAddress(addr); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		out[canonicalKey(u)] = addr
	}
}

func readURLMap(file string) (map[string]string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return loadURLMap(f)
}

// listParams are query keys of list and pagination pages; such pages are named after their
// parameters, not after a title that repeats on every page of the list.
var listParams = map[string]bool{
	"sayfa": true, "page": true, "p": true, "pg": true, "kat": true, "kategori": true, "cat": true,
	"category": true, "sort": true, "order": true, "sira": true, "q": true, "s": true, "ara": true, "search": true,
}

func isListQuery(raw string) bool {
	for _, p := range splitQuery(raw) {
		if k, err := url.QueryUnescape(p.key); err == nil && listParams[strings.ToLower(k)] {
			return true
		}
	}
	return false
}

// paramSlug names a page after its parameters: kat=5&sayfa=2 -> kat-5/sayfa-2.
func paramSlug(raw string) string {
	pairs := splitQuery(raw)
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})
	segs := make([]string, 0, len(pairs))
	for _, p := range pairs {
		pair := p.key
		if p.value != "" {
			pair += "=" + p.value
		}
		if s := strings.ToLower(querySlug(pair, "")); s != "" {
			segs = append(segs, s)
		}
	}
	return strings.Join(segs, "/")
}

// scriptGroup is the folder of a dynamic page: /haber.asp -> "haber", /a/detay.php -> "a/detay",
// /default.asp and /index.php -> "" (the root).
func scriptGroup(u *url.URL) string {
	safe := safePath(cleanPath(u.EscapedPath()))
	if safe == "" {
		return ""
	}
	dir, base := path.Split(strings.TrimSuffix(safe, "/"))
	stem := strings.TrimSuffix(base, path.Ext(base))
	if low := strings.ToLower(stem); low == "default" || low == "index" {
		return strings.Trim(dir, "/")
	}
	return strings.ToLower(strings.Trim(path.Join(dir, stem), "/"))
}

var translit = map[rune]string{
	'ç': "c", 'ğ': "g", 'ı': "i", 'İ': "i", 'ö': "o", 'ş': "s", 'ü': "u", 'â': "a", 'î': "i", 'û': "u",
	'à': "a", 'á': "a", 'ä': "a", 'ã': "a", 'å': "a", 'è': "e", 'é': "e", 'ê': "e", 'ë': "e", 'ì': "i",
	'í': "i", 'ï': "i", 'ñ': "n", 'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ø': "o", 'ù': "u", 'ú': "u",
	'ý': "y", 'ÿ': "y", 'ß': "ss", 'æ': "ae", 'œ': "oe", 'ł': "l", 'ś': "s", 'ź': "z", 'ż': "z", 'ć': "c",
	'ń': "n", 'ą': "a", 'ę': "e", 'č': "c", 'ř': "r", 'š': "s", 'ž': "z", 'ě': "e", 'ů': "u",
}

// slugify turns a title into an ASCII address segment: "Yeni Ürün Çıktı!" -> "yeni-urun-cikti".
func slugify(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range s {
		if t, ok := translit[r]; ok {
			b.WriteString(t)
			dash = false
			continue
		}
		r = unicode.ToLower(r)
		if t, ok := translit[r]; ok {
			b.WriteString(t)
			dash = false
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 60 {
		out = out[:60]
		if i := strings.LastIndexByte(out, '-'); i > 20 {
			out = out[:i]
		}
		out = strings.Trim(out, "-")
	}
	return out
}

var (
	titleRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	h1Re      = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	ogTitleRe = regexp.MustCompile(`(?is)<meta\b[^>]*\bproperty\s*=\s*["']og:title["'][^>]*>`)
	contentRe = regexp.MustCompile(`(?is)\bcontent\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	tagRe     = regexp.MustCompile(`(?s)<[^>]*>`)
	spaceRe   = regexp.MustCompile(`\s+`)
)

// pageTitle reads the title of a saved page (else its h1, else og:title), decoded.
func pageTitle(body []byte, contentType string) string {
	enc := detectEncoding(contentType, body)
	head := body
	if len(head) > 256<<10 {
		head = head[:256<<10]
	}
	text := decodeAttr(enc, head)
	clean := func(s string) string {
		return strings.TrimSpace(spaceRe.ReplaceAllString(html.UnescapeString(tagRe.ReplaceAllString(s, " ")), " "))
	}
	if m := titleRe.FindStringSubmatch(text); m != nil {
		if t := clean(m[1]); t != "" {
			return t
		}
	}
	if m := h1Re.FindStringSubmatch(text); m != nil {
		if t := clean(m[1]); t != "" {
			return t
		}
	}
	if tag := ogTitleRe.FindString(text); tag != "" {
		if m := contentRe.FindStringSubmatch(tag); m != nil {
			return clean(m[1] + m[2])
		}
	}
	return ""
}

var titleSeparators = []string{" | ", " - ", " – ", " — ", " :: ", " » "}

// splitTitleSuffix splits "Page | Company" at its last separator.
func splitTitleSuffix(t string) (head, suffix string) {
	best := -1
	sep := ""
	for _, s := range titleSeparators {
		if i := strings.LastIndex(t, s); i > best {
			best, sep = i, s
		}
	}
	if best <= 0 {
		return t, ""
	}
	return t[:best], t[best+len(sep):]
}

// commonTitleSuffix finds the site-wide part of the titles (" | Company"): the suffix most
// pages share, when at least two and half of them have it.
func commonTitleSuffix(titles []string) string {
	count := map[string]int{}
	for _, t := range titles {
		if _, s := splitTitleSuffix(t); s != "" {
			count[s]++
		}
	}
	best, n := "", 0
	for s, c := range count {
		if c > n || (c == n && s < best) {
			best, n = s, c
		}
	}
	if n >= 2 && n*2 >= len(titles) {
		return best
	}
	return ""
}

func stripTitleSuffix(t, suffix string) string {
	if suffix == "" {
		return t
	}
	if head, s := splitTitleSuffix(t); s == suffix {
		return head
	}
	return t
}

// dynamicPage is one dynamic page waiting for its address.
type dynamicPage struct {
	key   string
	url   *url.URL
	title string
}

// planDynamic gives dynamic pages their clean addresses. Input order does not matter: pages
// are sorted by key, so the same site always gets the same addresses. taken holds the files
// already used (lower case) and is updated.
func planDynamic(pages []dynamicPage, taken map[string]bool) map[string]pagePlan {
	sort.Slice(pages, func(i, j int) bool { return pages[i].key < pages[j].key })
	titles := make([]string, 0, len(pages))
	for _, p := range pages {
		if p.title != "" {
			titles = append(titles, p.title)
		}
	}
	suffix := commonTitleSuffix(titles)
	type draft struct {
		group, slug string
		query       string
	}
	drafts := make([]draft, len(pages))
	slugCount := map[string]int{}
	for i, p := range pages {
		q := withoutTracking(p.url.RawQuery)
		d := draft{group: scriptGroup(p.url), query: q}
		if q != "" && !isListQuery(q) {
			d.slug = slugify(stripTitleSuffix(p.title, suffix))
		}
		drafts[i] = d
		if d.slug != "" {
			slugCount[d.group+"/"+d.slug]++
		}
	}
	out := make(map[string]pagePlan, len(pages))
	for i, p := range pages {
		d := drafts[i]
		name := d.slug
		if name == "" || slugCount[d.group+"/"+d.slug] > 1 {
			// No title, a title shared with another page, or a list page: the parameters.
			name = paramSlug(d.query)
		}
		base := strings.Trim(path.Join(d.group, name), "/")
		if base == "" && taken["index.html"] {
			// /default.asp next to the real start page keeps its own name.
			stem := path.Base(p.url.Path)
			if base = strings.ToLower(slugToken(strings.TrimSuffix(stem, path.Ext(stem)))); base == "" {
				base = "home"
			}
		}
		plan := planForFileBase(base)
		for n := 2; taken[strings.ToLower(plan.file)]; n++ {
			plan = planForFileBase(fmt.Sprintf("%s-%d", base, n))
		}
		taken[strings.ToLower(plan.file)] = true
		out[p.key] = plan
	}
	return out
}

func planForFileBase(base string) pagePlan {
	if base == "" {
		return pagePlan{file: "index.html", address: "/"}
	}
	return pagePlan{file: base + "/index.html", address: "/" + base + "/"}
}
