package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
)

var zipTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

type resource struct {
	Key          string
	URL          *url.URL
	FinalURL     *url.URL
	RequestedURL string
	Type         string
	MimeType     string
	Status       int
	Headers      map[string]string
	BodyPath     string
	BodySize     int64
	Digest       string
	Order        int
	IsMainDoc    bool
	Path         string // output path once finalized
}

type pageResult struct {
	RequestedURL string
	FinalURL     string
	FinalKey     string
	RequestedKey string
	Depth        int
	Status       int
	Path         string
	Forms        []formInfo
}

type failure struct {
	URL    string `json:"url"`
	Reason string `json:"reason,omitempty"`
	Status int    `json:"status,omitempty"`
	Kind   string `json:"kind,omitempty"`
}

type externalDomain struct {
	Domain   string   `json:"domain"`
	Count    int      `json:"count"`
	Examples []string `json:"examples,omitempty"`
}

type skippedURL struct {
	URL    string `json:"url"`
	Reason string `json:"reason"`
}

type collector struct {
	mu               sync.Mutex
	scope            scope
	resources        map[string]*resource
	aliases          map[string]string
	pages            []pageResult
	visitedKeys      map[string]bool
	external         map[string]*externalDomain
	externalURLs     map[string]bool
	failures         map[string]failure
	skipped          []skippedURL
	skippedKeys      map[string]bool
	dynamic          map[string]bool
	unresolved       map[string]bool
	limitReasons     []string
	order            int
	formsByPage      map[string][]formInfo
	retries          []retryRecord
	interactions     int
	dir              string // temporary directory holding downloaded bodies
	crawlDelay       time.Duration
	robotsCrawlDelay time.Duration
	crawlDelayCapped bool
}

func newCollector(s scope) *collector {
	return &collector{
		scope:        s,
		resources:    map[string]*resource{},
		aliases:      map[string]string{},
		visitedKeys:  map[string]bool{},
		external:     map[string]*externalDomain{},
		externalURLs: map[string]bool{},
		failures:     map[string]failure{},
		skippedKeys:  map[string]bool{},
		dynamic:      map[string]bool{},
		unresolved:   map[string]bool{},
		formsByPage:  map[string][]formInfo{},
	}
}

func (c *collector) noteCrawlDelay(effective, robots time.Duration, capped bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.crawlDelay, c.robotsCrawlDelay, c.crawlDelayCapped = effective, robots, capped
}

func (c *collector) tempDir() string {
	if c.dir == "" {
		dir, err := os.MkdirTemp("", "siteexport-*")
		if err == nil {
			c.dir = dir
		}
	}
	return c.dir
}

// cleanup removes the downloaded body files. It is called after the ZIP and sidecars are
// written.
func (c *collector) cleanup() {
	c.mu.Lock()
	dir := c.dir
	c.dir = ""
	c.mu.Unlock()
	if dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func (c *collector) writeBody(data []byte) (string, error) {
	dir := c.tempDir()
	if dir == "" {
		return "", fmt.Errorf("cannot create a temporary directory")
	}
	f, err := os.CreateTemp(dir, "rewrite-*")
	if err != nil {
		return "", err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil {
		_ = os.Remove(f.Name())
		return "", werr
	}
	if cerr != nil {
		_ = os.Remove(f.Name())
		return "", cerr
	}
	return f.Name(), nil
}

func (c *collector) noteExternal(u *url.URL, example string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noteExternalLocked(u, example)
}

func (c *collector) noteExternalLocked(u *url.URL, example string) {
	if u == nil {
		return
	}
	domain := strings.ToLower(u.Hostname())
	if p := u.Port(); p != "" && p != "80" && p != "443" {
		domain += ":" + p
	}
	c.externalURLs[example] = true
	d := c.external[domain]
	if d == nil {
		d = &externalDomain{Domain: domain}
		c.external[domain] = d
	}
	d.Count++
	if len(d.Examples) < 5 && !containsString(d.Examples, example) {
		d.Examples = append(d.Examples, example)
	}
}

func (c *collector) noteFailure(f failure) {
	if f.URL == "" {
		return
	}
	if _, ok := c.failures[f.URL]; !ok {
		c.failures[f.URL] = f
	}
}

func (c *collector) noteSkipped(rawurl, reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.skipped = append(c.skipped, skippedURL{URL: rawurl, Reason: reason})
	if u, err := url.Parse(rawurl); err == nil {
		c.skippedKeys[canonicalKey(u)] = true
	}
}

func (c *collector) noteLimit(reason string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !containsString(c.limitReasons, reason) {
		c.limitReasons = append(c.limitReasons, reason)
	}
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// addResource stores the first response for a canonical URL key. Later captures of the same
// URL (another page asked for the same stylesheet) are not stored again.
func (c *collector) addResource(r *resource, external bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if external {
		c.noteExternalLocked(r.FinalURL, r.FinalURL.String())
		return false
	}
	if r.Key == "" {
		return false
	}
	if _, ok := c.resources[r.Key]; ok {
		return false
	}
	c.order++
	r.Order = c.order
	c.resources[r.Key] = r
	if r.Type == "xhr" || r.Type == "fetch" || r.Type == "websocket" || r.Type == "eventsource" {
		c.dynamic[r.FinalURL.String()] = true
	}
	return true
}

func (c *collector) hasResource(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.resources[key]
	return ok
}

func (c *collector) addAlias(fromKey, toKey string) {
	if fromKey == "" || toKey == "" || fromKey == toKey {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.aliases[fromKey] = toKey
}

func (c *collector) addPage(p pageResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pages = append(c.pages, p)
	if p.RequestedKey != "" && p.FinalKey != "" && p.RequestedKey != p.FinalKey {
		c.aliases[p.RequestedKey] = p.FinalKey
	}
	if len(p.Forms) > 0 {
		c.formsByPage[p.FinalKey] = append(c.formsByPage[p.FinalKey], p.Forms...)
	}
}

func (c *collector) markVisited(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.visitedKeys[key] {
		return false
	}
	c.visitedKeys[key] = true
	return true
}

func (c *collector) noteDynamic(u *url.URL) {
	if u == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dynamic[u.String()] = true
}

func (c *collector) noteUnresolved(raw string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unresolved[raw] = true
}

func (c *collector) noteRetry(r retryRecord) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.retries = append(c.retries, r)
}

func (c *collector) noteInteractions(n int) {
	if n <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.interactions += n
}

// finalStore is the deduplicated set of files that ends up in the ZIP, plus the lookup
// tables used for link rewriting and redirects.
type finalStore struct {
	files        map[string]string // canonical path -> temporary file on disk
	pathsByKey   map[string]string // canonical URL key -> canonical output path
	spellings    map[string]*url.URL
	redirects    map[string]string // old path+query -> new path
	reportPages  []pageResult
	reportFiles  []fileReport
	duplicateCnt int
}

type fileReport struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	Type   string `json:"type"`
	Bytes  int    `json:"bytes"`
	Digest string `json:"digest"`
}

func (c *collector) resolveKeyPath(key string, paths map[string]string) (string, bool) {
	for i := 0; i < 8; i++ {
		if p, ok := paths[key]; ok {
			return p, true
		}
		next, ok := c.aliases[key]
		if !ok || next == key {
			return "", false
		}
		key = next
	}
	return "", false
}

func (c *collector) finalize() *finalStore {
	c.mu.Lock()
	defer c.mu.Unlock()

	fs := &finalStore{
		files:       map[string]string{},
		pathsByKey:  map[string]string{},
		spellings:   map[string]*url.URL{},
		redirects:   map[string]string{},
		reportPages: append([]pageResult(nil), c.pages...),
	}

	keys := make([]string, 0, len(c.resources))
	for k := range c.resources {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ai, aj := c.resources[keys[i]], c.resources[keys[j]]
		if ai.Order != aj.Order {
			return ai.Order < aj.Order
		}
		return keys[i] < keys[j]
	})

	alloc := newPathAllocator()
	digestToPath := map[string]string{}
	digestToURL := map[string]string{}
	// First assign a candidate path to each resource; page vs asset is decided by IsMainDoc.
	for _, k := range keys {
		r := c.resources[k]
		if r.BodyPath == "" {
			continue
		}
		var candidate string
		if r.IsMainDoc {
			candidate = pagePath(r.FinalURL)
		} else {
			candidate = assetPath(r.FinalURL)
		}
		r.Path = alloc.take(candidate)
		if r.Digest == "" {
			digest, size, err := fileDigest(r.BodyPath)
			if err != nil {
				c.failures[r.FinalURL.String()] = failure{URL: r.FinalURL.String(), Reason: err.Error(), Kind: r.Type}
				continue
			}
			r.Digest, r.BodySize = digest, size
		}
		if existing, ok := digestToPath[r.Digest]; ok {
			fs.pathsByKey[k] = existing
			fs.duplicateCnt++
			if r.IsMainDoc {
				old := oldPathAndQuery(r.FinalURL)
				if p := c.requestedPath(k); p != "" {
					old = p
				}
				// A duplicate page points to the first page with the same bytes.
				addRedirect(fs.redirects, old, "/"+existing)
			}
			continue
		}
		digestToPath[r.Digest] = r.Path
		digestToURL[r.Digest] = r.FinalURL.String()
		fs.pathsByKey[k] = r.Path
		fs.files[r.Path] = r.BodyPath
		fs.reportFiles = append(fs.reportFiles, fileReport{
			Path: r.Path, URL: r.FinalURL.String(), Type: r.Type, Bytes: int(r.BodySize), Digest: r.Digest,
		})
	}

	// Pages that redirected or differed in case still redirect to their final file.
	for _, pg := range c.pages {
		target, ok := c.resolveKeyPath(pg.FinalKey, fs.pathsByKey)
		if !ok {
			if t, ok2 := fs.pathsByKey[pg.RequestedKey]; ok2 {
				target = t
			} else {
				continue
			}
		}
		old := ""
		if u, err := url.Parse(pg.RequestedURL); err == nil {
			old = oldPathAndQuery(u)
		}
		if old == "" {
			continue
		}
		to := "/" + strings.TrimPrefix(target, "/")
		if old != to && !defaultIndexRedirect(old, target) {
			addRedirect(fs.redirects, old, to)
		}
		if pg.Path == "" {
			pg.Path = target
			for i := range fs.reportPages {
				if fs.reportPages[i].RequestedURL == pg.RequestedURL {
					fs.reportPages[i].Path = target
				}
			}
		}
	}

	// Reserve the suffix of every unique path, then rewrite HTML and CSS one file at a
	// time. Bodies stay on disk; only the file being rewritten is in memory.
	byPath := map[string]*resource{}
	for _, k := range keys {
		r := c.resources[k]
		if r.BodyPath == "" || fs.pathsByKey[k] != r.Path {
			continue
		}
		if _, ok := fs.files[r.Path]; ok {
			byPath[r.Path] = r
		}
	}
	sink := &storeSink{c: c, fs: fs}

	for _, p := range sortedKeys(byPath) {
		r := byPath[p]
		data, err := os.ReadFile(r.BodyPath)
		if err != nil {
			c.failures[r.FinalURL.String()] = failure{URL: r.FinalURL.String(), Reason: err.Error(), Kind: r.Type}
			continue
		}
		enc := detectEncoding(r.Headers["content-type"], data)
		var rewritten []byte
		switch {
		case r.IsMainDoc || strings.HasPrefix(strings.ToLower(r.MimeType), "text/html"):
			base := findBase(data, r.FinalURL, enc)
			out, err := scanHTML(data, r.FinalURL, r.Path, enc, base, sink, nil)
			if err != nil {
				c.failures[r.FinalURL.String()] = failure{URL: r.FinalURL.String(), Reason: err.Error(), Kind: r.Type}
				continue
			}
			// Keep the original server HTML bytes, changing only the URL attributes.
			if out != nil {
				rewritten = out
			}
		case strings.HasPrefix(strings.ToLower(r.MimeType), "text/css") || strings.EqualFold(path.Ext(r.Path), ".css"):
			su := &scopedURL{u: r.FinalURL, base: r.FinalURL, from: r.Path, sink: sink, scope: c.scope}
			if out, ok := rewriteCSSBytes(data, su); ok {
				rewritten = []byte(out)
			}
		}
		if rewritten != nil {
			newPath, err := c.writeBody(rewritten)
			if err != nil {
				c.failures[r.FinalURL.String()] = failure{URL: r.FinalURL.String(), Reason: err.Error(), Kind: r.Type}
				continue
			}
			fs.files[p] = newPath
		}
		for i := range fs.reportFiles {
			if fs.reportFiles[i].Path == p {
				if info, err := os.Stat(fs.files[p]); err == nil {
					fs.reportFiles[i].Bytes = int(info.Size())
				}
			}
		}
	}
	return fs
}

func fileDigest(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (c *collector) requestedPath(key string) string {
	for _, pg := range c.pages {
		if pg.FinalKey == key || pg.RequestedKey == key {
			if u, err := url.Parse(pg.RequestedURL); err == nil {
				return oldPathAndQuery(u)
			}
		}
	}
	return ""
}

// defaultIndexRedirect reports whether the old address already serves the file under its
// usual directory index without a redirect.
func defaultIndexRedirect(old, target string) bool {
	trimmed := strings.TrimPrefix(old, "/")
	if strings.HasSuffix(old, "/") {
		return strings.HasSuffix(target, "index.html") && strings.TrimSuffix(target, "index.html") == trimmed
	}
	return old == "/" && target == "index.html"
}

func addRedirect(m map[string]string, from, to string) {
	if from == "" || to == "" || from == to {
		return
	}
	if around, ok := m[from]; ok && around == to {
		return
	}
	m[from] = to
}

func (fs *finalStore) redirectList() []redirectEntry {
	out := make([]redirectEntry, 0, len(fs.redirects))
	for _, from := range sortedKeys(fs.redirects) {
		out = append(out, redirectEntry{From: maskPathQuery(from), To: maskPathQuery(fs.redirects[from])})
	}
	return out
}

type redirectEntry struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// storeSink resolves links to local paths and records external/unresolved references.
type storeSink struct {
	c  *collector
	fs *finalStore
}

func (s *storeSink) local(u *url.URL) (string, bool) {
	key := canonicalKey(u)
	return s.c.resolveKeyPath(key, s.fs.pathsByKey)
}

func (s *storeSink) external(u *url.URL) {
	s.c.noteExternalLocked(u, u.String())
}

func (s *storeSink) unresolved(u *url.URL) {
	s.c.unresolved[u.String()] = true
}

// writeZip writes the unique files at the root of a ZIP archive, streaming each from disk.
func writeZip(w io.Writer, files map[string]string) error {
	zw := zip.NewWriter(w)
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		src, err := os.Open(files[p])
		if err != nil {
			return err
		}
		header := &zip.FileHeader{Name: p, Method: zip.Deflate}
		header.SetModTime(zipTime)
		fw, err := zw.CreateHeader(header)
		if err != nil {
			_ = src.Close()
			return err
		}
		_, err = io.Copy(fw, src)
		cerr := src.Close()
		if err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

func zipSummary(files map[string]string) string {
	var total int64
	for _, path := range files {
		if info, err := os.Stat(path); err == nil {
			total += info.Size()
		}
	}
	return fmt.Sprintf("%d files, %d bytes", len(files), total)
}
