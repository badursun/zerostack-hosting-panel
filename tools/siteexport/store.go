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
	"regexp"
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
	urls             urlPolicy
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
	addresses    map[string]string // page file -> the address visitors use ("/about", "/haber/x/")
	urls         []urlEntry        // every page: old address -> new address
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
		addresses:   map[string]string{},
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

	plans := c.planPages(keys)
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
		plan, isPage := plans[k]
		if isPage {
			candidate = plan.file
		} else {
			candidate = assetPath(r.FinalURL)
		}
		r.Path = alloc.take(candidate)
		if isPage && r.Path != candidate {
			plan = planForFile(r.Path, path.Ext(plan.address) == "" && !strings.HasSuffix(plan.address, "/"))
		}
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
				addRedirect(fs.redirects, old, fs.address(existing))
			}
			continue
		}
		digestToPath[r.Digest] = r.Path
		digestToURL[r.Digest] = r.FinalURL.String()
		if isPage {
			fs.addresses[r.Path] = plan.address
		}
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
		old, same := "", ""
		if u, err := url.Parse(pg.RequestedURL); err == nil {
			old = oldPathAndQuery(u)
			// Tracking parameters do not make another address.
			same = cleanPath(u.EscapedPath())
			if q := withoutTracking(u.RawQuery); q != "" {
				same += "?" + q
			}
		}
		if old == "" {
			continue
		}
		to := fs.address(target)
		fs.urls = append(fs.urls, urlEntry{Old: same, New: to})
		if same != to {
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
			if addr := fs.address(r.Path); addr != "/"+r.Path {
				// The page is also reachable at its file name; tell search engines which one counts.
				if out == nil {
					out = data
				}
				out = ensureCanonical(out, addr)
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

// address is the address of an exported file: a page's clean address, else its path.
func (fs *finalStore) address(file string) string {
	if a, ok := fs.addresses[file]; ok {
		return a
	}
	return "/" + strings.TrimPrefix(file, "/")
}

type urlEntry struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// urlList is the old -> new address table of every page, sorted, with sensitive values masked.
func (fs *finalStore) urlList() []urlEntry {
	seen := map[string]bool{}
	out := make([]urlEntry, 0, len(fs.urls))
	for _, e := range fs.urls {
		e = urlEntry{Old: maskPathQuery(e.Old), New: maskPathQuery(e.New)}
		if !seen[e.Old] {
			seen[e.Old] = true
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Old < out[j].Old })
	return out
}

// planPages decides the file and address of every saved page (see urls.go).
func (c *collector) planPages(keys []string) map[string]pagePlan {
	plans := map[string]pagePlan{}
	taken := map[string]bool{}
	var dynamic []dynamicPage
	var fixed []string
	for _, k := range keys {
		r := c.resources[k]
		if !r.IsMainDoc || r.BodyPath == "" {
			continue
		}
		if addr, ok := c.urlOverride(k); ok {
			if plan, err := planForAddress(addr); err == nil {
				plans[k] = plan
				taken[strings.ToLower(plan.file)] = true
				continue
			}
		}
		if isDynamicPage(r.FinalURL) && !c.urls.keepDynamic {
			dynamic = append(dynamic, dynamicPage{key: k, url: r.FinalURL, title: c.savedTitle(r)})
			continue
		}
		fixed = append(fixed, k)
	}
	for _, k := range fixed {
		r := c.resources[k]
		plan, ok := pagePlan{}, false
		if !isDynamicPage(r.FinalURL) {
			plan, ok = staticPlan(r.FinalURL)
		}
		if !ok {
			plan = planForFile(pagePath(r.FinalURL), false)
		}
		plans[k] = plan
		taken[strings.ToLower(plan.file)] = true
	}
	for k, plan := range planDynamic(dynamic, taken) {
		plans[k] = plan
	}
	return plans
}

// urlOverride finds a -url-map address for a page, by its final or requested address.
func (c *collector) urlOverride(key string) (string, bool) {
	if len(c.urls.overrides) == 0 {
		return "", false
	}
	if a, ok := c.urls.overrides[key]; ok {
		return a, true
	}
	for _, pg := range c.pages {
		if pg.FinalKey == key {
			if a, ok := c.urls.overrides[pg.RequestedKey]; ok {
				return a, true
			}
		}
	}
	return "", false
}

// savedTitle reads the title of a saved page from the start of its body.
func (c *collector) savedTitle(r *resource) string {
	f, err := os.Open(r.BodyPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	head, _ := io.ReadAll(io.LimitReader(f, 256<<10))
	return pageTitle(head, r.Headers["content-type"])
}

var canonicalLinkRe = regexp.MustCompile(`(?is)<link\b[^>]*\brel\s*=\s*["']?canonical\b`)
var headEndRe = regexp.MustCompile(`(?i)</head\s*>`)

// ensureCanonical adds <link rel="canonical"> with the page's address before </head> when the
// page has none. An existing one is left to the link rewriting.
func ensureCanonical(doc []byte, address string) []byte {
	if canonicalLinkRe.Match(doc) {
		return doc
	}
	loc := headEndRe.FindIndex(doc)
	if loc == nil {
		return doc
	}
	tag := `<link rel="canonical" href="` + escapeAttrValue(address, '"') + `">`
	out := make([]byte, 0, len(doc)+len(tag))
	out = append(out, doc[:loc[0]]...)
	out = append(out, tag...)
	return append(out, doc[loc[0]:]...)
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

func (s *storeSink) address(file string) string {
	if a, ok := s.fs.addresses[file]; ok {
		return a
	}
	return ""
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
