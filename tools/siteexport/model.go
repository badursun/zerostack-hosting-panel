package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"
)

// Options are the command's flags.
type Options struct {
	StartURL     string
	Out          string
	MaxPages     int
	MaxDepth     int
	Concurrency  int
	Delay        time.Duration
	Timeout      time.Duration
	MaxFileSize  int64
	MaxTotalSize int64
	Chrome       string
	UserAgent    string
	IgnoreRobots bool
	KeepDynamic  bool
	URLMap       string
}

func defaultOptions() Options {
	return Options{
		MaxPages:     2000,
		MaxDepth:     4,
		Concurrency:  2,
		Delay:        200 * time.Millisecond,
		Timeout:      30 * time.Second,
		MaxFileSize:  32 << 20,
		MaxTotalSize: 1 << 30,
		UserAgent:    "ZeroStack-siteexport/0.1",
	}
}

// scope is the site being exported: the start host without a leading www and its
// effective port. Both http and https, and the www and bare host, belong to it.
type scope struct {
	host string
	port string
}

func newScope(start *url.URL) scope {
	host := strings.ToLower(strings.TrimSuffix(start.Hostname(), "."))
	port := effectivePort(start)
	if strings.HasPrefix(host, "www.") {
		host = strings.TrimPrefix(host, "www.")
	}
	s := scope{host: host}
	if port != "80" && port != "443" {
		s.port = port
	}
	return s
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	default:
		return "80"
	}
}

func (s scope) allows(u *url.URL) bool {
	if u == nil || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host != s.host && host != "www."+s.host {
		return false
	}
	port := effectivePort(u)
	if s.port != "" {
		return port == s.port
	}
	return port == "80" || port == "443"
}

// canonicalKey identifies a same-site resource. The host and scheme do not take part:
// www/bare and http/https are one site. The path is compared without case (IIS) and the
// query is sorted so parameter order does not create a second copy.
func canonicalKey(u *url.URL) string {
	p := cleanPath(u.EscapedPath())
	q := sortedQuery(withoutTracking(u.RawQuery))
	p = strings.ToLower(p)
	if q != "" {
		return p + "?" + q
	}
	return p
}

func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	// Keep a trailing slash: it decides whether a page is a directory index.
	trailing := strings.HasSuffix(p, "/")
	p = path.Clean(p)
	if p == "." {
		p = "/"
	}
	if trailing && p != "/" {
		p += "/"
	}
	return p
}

type queryPair struct{ key, value string }

func splitQuery(raw string) []queryPair {
	if raw == "" {
		return nil
	}
	var out []queryPair
	for _, part := range strings.Split(raw, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		out = append(out, queryPair{k, v})
	}
	return out
}

func sortedQuery(raw string) string {
	pairs := splitQuery(raw)
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		if p.value == "" {
			parts = append(parts, p.key)
		} else {
			parts = append(parts, p.key+"="+p.value)
		}
	}
	return strings.Join(parts, "&")
}

func oldPathAndQuery(u *url.URL) string {
	p := cleanPath(u.EscapedPath())
	if u.RawQuery != "" {
		return p + "?" + u.RawQuery
	}
	return p
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:4])
}

// safeSegment turns one URL path segment into a safe ASCII file name. Case is kept so
// the first spelling seen is what ends up on disk.
func safeSegment(seg string) string {
	decoded, err := url.PathUnescape(seg)
	if err != nil {
		decoded = seg
	}
	if sensitivePathSegment(decoded) {
		ext := path.Ext(decoded)
		if len(ext) > 10 {
			ext = ""
		}
		for _, r := range ext {
			if r != '.' && !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') {
				ext = ""
				break
			}
		}
		return "s-" + shortHash(decoded) + ext
	}
	var b strings.Builder
	for _, r := range decoded {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		default:
			if r < 128 {
				b.WriteByte('-')
			} else {
				fmt.Fprintf(&b, "-%x", r)
			}
		}
	}
	out := strings.Trim(b.String(), ".- ")
	if out == "" || out == "." || out == ".." {
		return "file"
	}
	if len(out) > 80 {
		out = fmt.Sprintf("%s-%s", out[:60], shortHash(decoded))
	}
	return out
}

func safePath(escaped string) string {
	segs := strings.Split(strings.TrimPrefix(cleanPath(escaped), "/"), "/")
	out := make([]string, 0, len(segs))
	for _, seg := range segs {
		if seg == "" {
			continue
		}
		out = append(out, safeSegment(seg))
	}
	return strings.Join(out, "/")
}

func isPageExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".htm", ".asp", ".aspx", ".php", ".jsp", ".jspx", ".cfm", ".shtml", ".stm":
		return true
	}
	return false
}

// pagePath maps one page URL to a stable file path. A query becomes part of the file
// name, so /urun.asp?kat=5&sayfa=2 has one file of its own.
func pagePath(u *url.URL) string {
	escaped := cleanPath(u.EscapedPath())
	if escaped == "/" {
		if q := querySlug(u.RawQuery, ""); q != "" {
			return "index-" + q + ".html"
		}
		return "index.html"
	}
	safe := safePath(escaped)
	if strings.HasSuffix(escaped, "/") {
		if safe == "" {
			safe = "index"
		}
		if q := querySlug(u.RawQuery, ""); q != "" {
			return path.Join(safe, "index-"+q+".html")
		}
		return path.Join(safe, "index.html")
	}
	dir, base := path.Split(safe)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if !isPageExtension(ext) {
		if ext == "" {
			// A page without an extension stays in its directory as an HTML file.
			ext = ".html"
		} else {
			stem = base
			ext = ".html"
		}
	} else {
		ext = ".html"
	}
	name := stem + ext
	if q := querySlug(u.RawQuery, stem); q != "" {
		name = stem + "-" + q + ext
	}
	return path.Join(dir, name)
}

// assetPath keeps an asset's original path (case-preserved, made safe). A query string
// becomes a suffix before the extension so two versions of a script or image both exist.
func assetPath(u *url.URL) string {
	safe := safePath(u.EscapedPath())
	if safe == "" {
		safe = "file"
	}
	if u.RawQuery == "" {
		return safe
	}
	dir, base := path.Split(safe)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	q := querySlug(u.RawQuery, stem)
	if q == "" {
		return safe
	}
	return path.Join(dir, stem+"-"+q+ext)
}

// querySlug turns sorted query parameters into a short ASCII name.
func querySlug(raw, fallback string) string {
	if raw == "" {
		return ""
	}
	pairs := splitQuery(raw)
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].key != pairs[j].key {
			return pairs[i].key < pairs[j].key
		}
		return pairs[i].value < pairs[j].value
	})
	var parts []string
	needsHash := false
	for _, p := range pairs {
		k, errK := url.QueryUnescape(p.key)
		v, errV := url.QueryUnescape(p.value)
		if errK != nil {
			k = p.key
		}
		if errV != nil {
			v = p.value
		}
		ks := slugToken(k)
		if ks == "" {
			needsHash = true
			ks = "q"
		}
		if v == "" {
			parts = append(parts, ks)
			continue
		}
		// Long or sensitive values (e-mail addresses, tokens, secrets) never go into a
		// file name; a short digest keeps the path stable and collision-resistant.
		if sensitiveQuery(k, v) || len(v) >= 16 {
			parts = append(parts, ks+"-"+shortHash(k+"="+v))
			continue
		}
		vs := slugToken(v)
		if vs == "" {
			needsHash = true
		}
		parts = append(parts, ks+"-"+vs)
	}
	slug := strings.Join(parts, "-")
	rawLen := len(strings.Join(parts, "-"))
	if rawLen > 60 {
		needsHash = true
	}
	if needsHash {
		if len(slug) > 48 {
			slug = strings.Trim(slug[:48], "-")
		}
		slug = strings.Trim(slug, "-") + "-" + shortHash(raw)
	}
	if slug == "" && fallback != "" {
		return fallback
	}
	return strings.Trim(slug, "-")
}

func slugToken(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			if r < 128 {
				b.WriteByte('-')
			} else {
				fmt.Fprintf(&b, "-%x", r)
				b.WriteByte('-')
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// pathAllocator hands out unique file paths, comparing without case.
type pathAllocator struct {
	used map[string]bool
}

func newPathAllocator() *pathAllocator { return &pathAllocator{used: map[string]bool{}} }

func (a *pathAllocator) take(p string) string {
	candidate := p
	dir, base := path.Split(p)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for n := 2; a.used[strings.ToLower(candidate)]; n++ {
		candidate = path.Join(dir, fmt.Sprintf("%s-%d%s", stem, n, ext))
	}
	a.used[strings.ToLower(candidate)] = true
	return candidate
}

func relativePath(from, to string) string {
	fromDir := path.Dir(from)
	if fromDir == "." || fromDir == "/" {
		fromDir = ""
	}
	fromParts := splitClean(fromDir)
	toParts := splitClean(to)
	common := 0
	for common < len(fromParts) && common < len(toParts) && fromParts[common] == toParts[common] {
		common++
	}
	var out []string
	for i := common; i < len(fromParts); i++ {
		out = append(out, "..")
	}
	out = append(out, toParts[common:]...)
	if len(out) == 0 {
		return path.Base(to)
	}
	return strings.Join(out, "/")
}

func splitClean(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" || p == "." {
		return nil
	}
	return strings.Split(p, "/")
}
