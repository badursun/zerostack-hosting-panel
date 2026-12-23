package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/fetch"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

const (
	networkQuiet    = 250 * time.Millisecond
	actionQuiet     = 180 * time.Millisecond
	maxIdleWait     = 8 * time.Second
	maxInteractions = 40
)

type retryRecord struct {
	URL     string `json:"url"`
	Status  int    `json:"status"`
	Attempt int    `json:"attempt"`
	WaitMs  int64  `json:"wait_ms"`
}

type captureFailure struct {
	URL    string
	Type   string
	Reason string
}

type capturedResponse struct {
	RequestID      network.RequestID
	RequestURL     string
	RequestMethod  string
	RequestHeaders map[string]string
	RequestPost    []byte
	URL            *url.URL
	Type           string
	Status         int
	MimeType       string
	Charset        string
	Headers        map[string]string
	BodyPath       string
	BodySize       int64
	Digest         string
	BodyErr        error
	Fetched        bool
	IsMainDoc      bool
	FrameID        cdp.FrameID
}

type captureState struct {
	mu           sync.Mutex
	requests     map[network.RequestID]*capturedRequest
	responses    map[network.RequestID]*capturedResponse
	order        []network.RequestID
	active       map[network.RequestID]bool
	failed       []captureFailure
	lastActivity time.Time
	mainDocID    network.RequestID
}

type capturedRequest struct {
	URL      string
	Method   string
	Headers  map[string]string
	PostData []byte
}

func newCapture() *captureState {
	return &captureState{
		requests:     map[network.RequestID]*capturedRequest{},
		responses:    map[network.RequestID]*capturedResponse{},
		active:       map[network.RequestID]bool{},
		lastActivity: time.Now(),
	}
}

func headerMap(h network.Headers) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		switch x := v.(type) {
		case string:
			out[strings.ToLower(k)] = x
		case []byte:
			out[strings.ToLower(k)] = string(x)
		default:
			out[strings.ToLower(k)] = fmt.Sprint(x)
		}
	}
	return out
}

func (c *captureState) handle(ev any, topFrame cdp.FrameID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastActivity = time.Now()
	switch e := ev.(type) {
	case *network.EventRequestWillBeSent:
		if e.Request != nil {
			var post []byte
			for _, entry := range e.Request.PostDataEntries {
				if entry != nil {
					post = append(post, entry.Bytes...)
				}
			}
			c.requests[e.RequestID] = &capturedRequest{
				URL: e.Request.URL, Method: e.Request.Method, Headers: headerMap(e.Request.Headers), PostData: post,
			}
			c.active[e.RequestID] = true
		}
	case *network.EventResponseReceived:
		if e.Response == nil {
			return
		}
		u, err := url.Parse(e.Response.URL)
		if err != nil {
			return
		}
		req := c.requests[e.RequestID]
		reqURL := e.Response.URL
		if req != nil && req.URL != "" {
			reqURL = req.URL
		}
		r := c.responses[e.RequestID]
		if r == nil {
			r = &capturedResponse{RequestID: e.RequestID}
			c.responses[e.RequestID] = r
			c.order = append(c.order, e.RequestID)
		}
		r.RequestURL = reqURL
		if req != nil {
			r.RequestMethod = req.Method
			r.RequestHeaders = cloneHeaders(req.Headers)
			r.RequestPost = append([]byte(nil), req.PostData...)
		}
		r.URL = u
		r.Type = strings.ToLower(string(e.Type))
		r.Status = int(e.Response.Status)
		r.MimeType = e.Response.MimeType
		r.Charset = e.Response.Charset
		r.Headers = headerMap(e.Response.Headers)
		r.FrameID = e.FrameID
		if e.Type == network.ResourceTypeDocument && e.FrameID == topFrame && c.mainDocID == "" {
			r.IsMainDoc = true
			c.mainDocID = e.RequestID
		}
	case *network.EventDataReceived:
		// only refresh lastActivity
	case *network.EventLoadingFinished:
		delete(c.active, e.RequestID)
	case *network.EventLoadingFailed:
		delete(c.active, e.RequestID)
		u := ""
		if r := c.responses[e.RequestID]; r != nil && r.URL != nil {
			u = r.URL.String()
		} else if req := c.requests[e.RequestID]; req != nil {
			u = req.URL
		}
		c.failed = append(c.failed, captureFailure{URL: u, Type: strings.ToLower(string(e.Type)), Reason: e.ErrorText})
	}
}

func (c *captureState) mainResponse() *capturedResponse {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mainDocID == "" {
		return nil
	}
	if r := c.responses[c.mainDocID]; r != nil {
		cp := *r
		return &cp
	}
	return nil
}

func (c *captureState) snapshot() (responses []capturedResponse, failed []captureFailure) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range c.order {
		if r := c.responses[id]; r != nil {
			cp := *r
			if r.URL != nil {
				u := *r.URL
				cp.URL = &u
			}
			cp.Headers = cloneHeaders(cp.Headers)
			cp.RequestHeaders = cloneHeaders(cp.RequestHeaders)
			cp.RequestPost = append([]byte(nil), cp.RequestPost...)
			responses = append(responses, cp)
		}
	}
	failed = append(failed, c.failed...)
	return
}

func (c *captureState) idle() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.active) == 0 && time.Since(c.lastActivity) >= networkQuiet
}

type worker struct {
	ctx      context.Context
	cancel   context.CancelFunc
	topFrame cdp.FrameID
	opts     Options
	scope    scope
	policy   *requestPolicy
	dl       *downloader
	col      *collector
	pacer    *pacer
	gateCh   chan *fetch.EventRequestPaused

	capMu sync.Mutex
	cap   *captureState
}

type pacer struct {
	mu    sync.Mutex
	delay time.Duration
	last  time.Time
}

func (p *pacer) wait(ctx context.Context) error {
	for {
		p.mu.Lock()
		wait := p.delay - time.Since(p.last)
		if wait <= 0 {
			p.last = time.Now()
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		if err := sleepCtx(ctx, wait); err != nil {
			return err
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func newWorker(parent context.Context, opts Options, policy *requestPolicy, col *collector, dl *downloader, p *pacer) (*worker, error) {
	w := &worker{opts: opts, scope: policy.scope, policy: policy, dl: dl, col: col, pacer: p}
	ctx, cancel := chromedp.NewContext(parent, chromedp.WithListener(w.onEvent))
	w.ctx, w.cancel = ctx, cancel
	w.gateCh = make(chan *fetch.EventRequestPaused, 512)
	go w.runGate()
	frameID, err := chromedp.Run(ctx, func(ctx context.Context, t *chromedp.Target) (cdp.FrameID, error) {
		res, err := cdp.Call(ctx, t, page.GetFrameTree, cdp.Empty{})
		if err != nil {
			return "", err
		}
		if res.FrameTree == nil {
			return "", errors.New("no frame tree")
		}
		// Intercept every request before it is sent. The gate refuses out-of-scope,
		// userinfo and private/reserved addresses, including each redirect hop.
		if _, err := cdp.Call(ctx, t, fetch.Enable, fetch.EnableParams{Patterns: []*fetch.RequestPattern{{
			URLPattern: "*", RequestStage: fetch.RequestStageRequest,
		}}}); err != nil {
			return "", err
		}
		return res.FrameTree.Frame.ID, nil
	})
	if err != nil {
		cancel()
		return nil, err
	}
	w.topFrame = frameID
	return w, nil
}

func (w *worker) runGate() {
	for {
		select {
		case <-w.ctx.Done():
			return
		case ev := <-w.gateCh:
			w.handleGate(ev)
		}
	}
}

func (w *worker) handleGate(ev *fetch.EventRequestPaused) {
	u, err := url.Parse(ev.Request.URL)
	allow, external, _ := w.policy.allowBrowserRequest(w.ctx, u)
	if err != nil {
		allow, external = false, false
	}
	ctx, cancel := w.actionContext()
	defer cancel()
	if allow {
		_, _ = chromedp.Call(ctx, fetch.ContinueRequest, fetch.ContinueRequestParams{RequestID: ev.RequestID})
		return
	}
	if external && w.col != nil && u != nil {
		w.col.noteExternal(u, u.String())
	}
	_, _ = chromedp.Call(ctx, fetch.FailRequest, fetch.FailRequestParams{
		RequestID: ev.RequestID, ErrorReason: network.ErrorReasonBlockedByClient,
	})
}

func (w *worker) onEvent(ev any) {
	if e, ok := ev.(*fetch.EventRequestPaused); ok {
		select {
		case w.gateCh <- e:
		default:
			// Never block the target's event reader: a full queue falls back to one
			// goroutine for this request.
			go w.handleGate(e)
		}
		return
	}
	w.capMu.Lock()
	c := w.cap
	w.capMu.Unlock()
	if c != nil {
		c.handle(ev, w.topFrame)
	}
}

func (w *worker) beginCapture() *captureState {
	c := newCapture()
	w.capMu.Lock()
	w.cap = c
	w.capMu.Unlock()
	return c
}

func (w *worker) endCapture() {
	w.capMu.Lock()
	w.cap = nil
	w.capMu.Unlock()
}

func (w *worker) actionContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(w.ctx, w.opts.Timeout)
}

func (w *worker) waitIdle(c *captureState, quiet, max time.Duration) {
	deadline := time.Now().Add(max)
	for {
		c.mu.Lock()
		idle := len(c.active) == 0 && time.Since(c.lastActivity) >= quiet
		c.mu.Unlock()
		if idle || time.Now().After(deadline) {
			return
		}
		if err := sleepCtx(w.ctx, 25*time.Millisecond); err != nil {
			return
		}
	}
}

func (w *worker) navigate(rawurl string) error {
	ctx, cancel := w.actionContext()
	defer cancel()
	return chromedp.Do(ctx, chromedp.Navigate(rawurl))
}

// downloadBodies fetches each new response body with the streaming, policy-checked
// downloader. The browser keeps running the page normally; bodies are stored on disk with
// the per-file and total limits enforced while reading.
func (w *worker) downloadBodies(c *captureState) {
	type item struct {
		id      network.RequestID
		url     *url.URL
		method  string
		headers map[string]string
		post    []byte
	}
	c.mu.Lock()
	var items []item
	for _, id := range c.order {
		r := c.responses[id]
		if r == nil || r.Fetched || r.URL == nil || r.Status < 200 || r.Status >= 300 || r.Status == 204 || r.Status == 205 {
			continue
		}
		if !w.scope.allows(r.URL) {
			continue
		}
		// Re-fetching a response with the original method and body could repeat a side
		// effect (a POST that creates/updates/deletes something). Only safe methods are
		// downloaded again; other responses are reported without being saved.
		method := strings.ToUpper(r.RequestMethod)
		if method != "GET" && method != "HEAD" {
			r.Fetched = true
			label := method
			if label == "" {
				label = "UNKNOWN"
			}
			r.BodyErr = fmt.Errorf("response to %s was not downloaded again to avoid repeating side effects", label)
			if w.col != nil {
				w.col.noteDynamic(r.URL)
			}
			continue
		}
		if w.col != nil && w.col.hasResource(canonicalKey(r.URL)) {
			r.Fetched = true
			continue
		}
		r.Fetched = true
		item := item{id: id, url: r.URL, method: r.RequestMethod, headers: cloneHeaders(r.RequestHeaders), post: r.RequestPost}
		if r.URL != nil {
			u := *r.URL
			item.url = &u
		}
		items = append(items, item)
	}
	c.mu.Unlock()
	for _, it := range items {
		ctx, cancel := w.actionContext()
		path, size, digest, err := w.dl.download(ctx, it.url, it.method, it.headers, it.post)
		cancel()
		c.mu.Lock()
		r := c.responses[it.id]
		if r != nil {
			if err != nil {
				r.BodyErr = err
			} else {
				r.BodyPath, r.BodySize, r.Digest = path, size, digest
			}
		}
		c.mu.Unlock()
	}
}

const scrollScript = `(async () => {
  const frame = () => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
  const height = () => Math.max(document.documentElement ? document.documentElement.scrollHeight : 0, document.body ? document.body.scrollHeight : 0);
  const step = Math.max(240, Math.floor(window.innerHeight * 0.7));
  let y = 0;
  for (let i = 0; i < 160; i++) {
    const h = height();
    window.scrollTo(0, Math.min(y, h));
    window.dispatchEvent(new Event('scroll'));
    await frame();
    if (y >= h) break;
    y += step;
  }
  window.scrollTo(0, height());
  window.dispatchEvent(new Event('scroll'));
  await frame();
  window.scrollTo(0, 0);
  window.dispatchEvent(new Event('scroll'));
  await frame();
  return "ok";
})()`

const clickScript = `(() => {
  const sel = '[role="tab"]:not([aria-selected="true"]), [aria-expanded="false"], [aria-controls], [data-toggle], [data-tab], .tab:not(.active), .accordion-header, .gallery a[href^="#"], .gallery button';
  const els = Array.from(document.querySelectorAll(sel));
  for (const el of els) {
    if (el.dataset.seClicked === '1') continue;
    if (el.closest('form')) continue;
    if (el.tagName === 'A') {
      const h = el.getAttribute('href') || '';
      if (h && !h.startsWith('#')) continue;
    }
    const r = el.getBoundingClientRect();
    if (r.width === 0 || r.height === 0) continue;
    el.dataset.seClicked = '1';
    if (el.scrollIntoView) el.scrollIntoView({block: 'center'});
    el.click();
    return (el.tagName + (el.id ? '#' + el.id : '')).trim();
  }
  return '';
})()`

func (w *worker) scrollPage() {
	ctx, cancel := w.actionContext()
	defer cancel()
	_, _ = chromedp.Run(ctx, chromedp.Evaluate[string](scrollScript, chromedp.EvalAwaitPromise))
}

func (w *worker) clickNext() string {
	ctx, cancel := w.actionContext()
	defer cancel()
	name, err := chromedp.Run(ctx, chromedp.Evaluate[string](clickScript))
	if err != nil {
		return ""
	}
	return name
}

func (w *worker) location() string {
	ctx, cancel := w.actionContext()
	defer cancel()
	loc, err := chromedp.Run(ctx, chromedp.Location())
	if err != nil {
		return ""
	}
	return loc
}

func (w *worker) domLinks() []string {
	ctx, cancel := w.actionContext()
	defer cancel()
	links, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`Array.from(document.querySelectorAll('a[href], area[href]')).map(a => a.href)`))
	if err != nil {
		return nil
	}
	return links
}

func retryWait(headers map[string]string, attempt int) time.Duration {
	if v := strings.TrimSpace(headers["retry-after"]); v != "" {
		if secs, err := strconv.Atoi(v); err == nil {
			if secs < 0 {
				secs = 0
			}
			if secs > 30 {
				secs = 30
			}
			return time.Duration(secs) * time.Second
		}
	}
	wait := 2 * time.Second << attempt
	if wait > 30*time.Second {
		wait = 30 * time.Second
	}
	return wait
}

type pageCapture struct {
	RequestedURL string
	Main         *capturedResponse
	Responses    []capturedResponse
	Failed       []captureFailure
	DomLinks     []string
	Interactions int
	Retried      int
}

func (w *worker) capturePage(pageURL string) (*pageCapture, error) {
	out := &pageCapture{RequestedURL: pageURL}
	for attempt := 0; attempt < 3; attempt++ {
		if err := w.pacer.wait(w.ctx); err != nil {
			return nil, err
		}
		c := w.beginCapture()
		if err := w.navigate(pageURL); err != nil {
			w.endCapture()
			return nil, err
		}
		w.waitIdle(c, networkQuiet, maxIdleWait)
		main := c.mainResponse()
		if main != nil && (main.Status == 429 || main.Status == 503) && attempt < 2 {
			wait := retryWait(main.Headers, attempt)
			w.endCapture()
			w.col.noteRetry(retryRecord{URL: pageURL, Status: main.Status, Attempt: attempt + 1, WaitMs: wait.Milliseconds()})
			out.Retried++
			if err := sleepCtx(w.ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if main == nil {
			// A navigation that failed before a response (for example a connection error).
			// NavigateResponse would have returned an error in most cases; report what we have.
			resp, failed := c.snapshot()
			w.endCapture()
			out.Responses, out.Failed = resp, failed
			return out, nil
		}
		if main.URL == nil || !w.scope.allows(main.URL) {
			resp, failed := c.snapshot()
			cp := *main
			out.Main = &cp
			w.endCapture()
			out.Responses, out.Failed = resp, failed
			return out, nil
		}
		before := w.location()
		if before != "" {
			if u, err := url.Parse(before); err != nil || !w.scope.allows(u) {
				resp, failed := c.snapshot()
				cp := *main
				out.Main = &cp
				w.endCapture()
				out.Responses, out.Failed = resp, failed
				return out, nil
			}
		}
		w.downloadBodies(c)
		if current := c.mainResponse(); current == nil || current.BodyErr != nil || current.BodyPath == "" {
			// The document itself could not be saved (for example it exceeded a size
			// limit): do not run scroll/click interactions for a page we cannot keep.
			resp, failed := c.snapshot()
			w.endCapture()
			out.Responses, out.Failed = resp, failed
			out.Main = current
			return out, nil
		}
		w.scrollPage()
		w.waitIdle(c, actionQuiet, maxIdleWait)
		w.downloadBodies(c)
		interactions := 0
		for interactions < maxInteractions {
			clicked := w.clickNext()
			if clicked == "" {
				break
			}
			interactions++
			w.waitIdle(c, actionQuiet, maxIdleWait)
			w.downloadBodies(c)
			if loc := w.location(); loc != "" && before != "" && loc != before {
				break
			}
		}
		w.scrollPage()
		w.waitIdle(c, actionQuiet, maxIdleWait)
		w.downloadBodies(c)
		if loc := w.location(); loc == "" || before == "" || loc == before {
			out.DomLinks = w.domLinks()
		}
		out.Interactions = interactions
		out.Responses, out.Failed = c.snapshot()
		for i := range out.Responses {
			if out.Responses[i].IsMainDoc {
				cp := out.Responses[i]
				out.Main = &cp
				break
			}
		}
		w.endCapture()
		return out, nil
	}
	return out, nil
}

type queueItem struct {
	URL   string
	Depth int
}

type workerResult struct {
	URL          string
	Depth        int
	Links        []string
	Err          error
	Interactions int
}

type crawlConfig struct {
	opts   Options
	scope  scope
	col    *collector
	robots robotsRules
}

func looksLikePage(u *url.URL) bool {
	if u == nil {
		return false
	}
	p := cleanPath(u.EscapedPath())
	if strings.HasSuffix(p, "/") {
		return true
	}
	ext := strings.ToLower(pathExt(p))
	return ext == "" || isPageExtension(ext)
}

func pathExt(p string) string {
	base := p
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		return base[i:]
	}
	return ""
}

func cleanPageURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported URL scheme")
	}
	if u.User != nil {
		return nil, fmt.Errorf("URL must not contain user credentials")
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("URL has no host")
	}
	u.Fragment = ""
	return u, nil
}

// processOutcome stores the captured page and its resources in the collector, and returns
// the links found on it.
func (cfg *crawlConfig) processOutcome(item queueItem, pc *pageCapture) workerResult {
	out := workerResult{URL: item.URL, Depth: item.Depth, Interactions: pc.Interactions}
	if pc.Main == nil {
		// The navigation produced no document response; report the loading failure if any.
		reason := "no document response"
		if len(pc.Failed) > 0 {
			reason = pc.Failed[0].Reason
		}
		cfg.col.noteFailure(failure{URL: item.URL, Reason: reason, Kind: "document"})
		out.Err = fmt.Errorf("no document response for %s: %s", item.URL, reason)
		return out
	}
	main := *pc.Main
	if main.URL == nil {
		main.URL, _ = url.Parse(item.URL)
	}
	// Failures for the page or its resources are recorded first; a failed main document
	// still leaves the resources that did arrive for the report.
	for _, f := range pc.Failed {
		if f.URL == "" {
			continue
		}
		u, err := url.Parse(f.URL)
		if err != nil {
			continue
		}
		if !cfg.scope.allows(u) {
			cfg.col.noteExternal(u, f.URL)
			continue
		}
		if strings.Contains(f.Reason, "ERR_ABORTED") {
			continue
		}
		cfg.col.noteFailure(failure{URL: f.URL, Reason: f.Reason, Kind: f.Type})
	}
	if main.Status >= 400 || main.Status == 0 {
		cfg.col.noteFailure(failure{URL: main.URL.String(), Status: main.Status, Reason: main.BodyErrString(), Kind: "document"})
		out.Err = fmt.Errorf("page %s returned status %d", item.URL, main.Status)
		return out
	}
	if !cfg.scope.allows(main.URL) {
		cfg.col.noteExternal(main.URL, main.URL.String())
		out.Err = fmt.Errorf("page %s redirected outside the site to %s", item.URL, main.URL)
		return out
	}
	if main.BodyPath == "" || main.BodyErr != nil {
		reason := main.BodyErrString()
		if reason == "" {
			reason = "document body was not saved"
		}
		cfg.col.noteFailure(failure{URL: main.URL.String(), Reason: reason, Kind: "document"})
		out.Err = fmt.Errorf("page %s could not be saved: %s", item.URL, reason)
		return out
	}
	body, readErr := os.ReadFile(main.BodyPath)
	if readErr != nil {
		cfg.col.noteFailure(failure{URL: main.URL.String(), Reason: readErr.Error(), Kind: "document"})
		out.Err = fmt.Errorf("page %s could not be read: %w", item.URL, readErr)
		return out
	}
	enc := detectEncoding(main.Headers["content-type"], body)
	base := findBase(body, main.URL, enc)
	var scan htmlScan
	_, _ = scanHTML(body, main.URL, "", enc, base, nil, &scan)
	links := append([]string(nil), scan.links...)
	links = append(links, pc.DomLinks...)
	out.Links = links

	// Store the main document (original server bytes; it is rewritten in finalize).
	finalKey := canonicalKey(main.URL)
	reqURL, _ := url.Parse(item.URL)
	requestedKey := ""
	if reqURL != nil {
		requestedKey = canonicalKey(reqURL)
	}
	docRes := &resource{
		Key: finalKey, URL: main.URL, FinalURL: main.URL, RequestedURL: item.URL,
		Type: "document", MimeType: main.MimeType, Status: main.Status, Headers: main.Headers,
		BodyPath: main.BodyPath, BodySize: main.BodySize, Digest: main.Digest, IsMainDoc: true,
	}
	if docRes.MimeType == "" {
		docRes.MimeType = "text/html"
	}
	cfg.col.addResource(docRes, false)
	if requestedKey != "" && requestedKey != finalKey {
		cfg.col.addAlias(requestedKey, finalKey)
	}
	cfg.col.addPage(pageResult{
		RequestedURL: item.URL, FinalURL: main.URL.String(), FinalKey: finalKey, RequestedKey: requestedKey,
		Depth: item.Depth, Status: main.Status, Forms: scan.forms,
	})
	// Store the other responses of this page.
	for i := range pc.Responses {
		r := pc.Responses[i]
		if r.IsMainDoc {
			continue
		}
		if r.URL == nil {
			continue
		}
		if !cfg.scope.allows(r.URL) {
			cfg.col.noteExternal(r.URL, r.URL.String())
			continue
		}
		if r.Status < 200 || r.Status >= 300 || r.Status == 204 || r.Status == 205 {
			if r.Status >= 400 {
				cfg.col.noteFailure(failure{URL: r.URL.String(), Status: r.Status, Kind: r.Type})
			}
			continue
		}
		if r.BodyErr != nil {
			cfg.col.noteFailure(failure{URL: r.URL.String(), Reason: r.BodyErr.Error(), Kind: r.Type})
			continue
		}
		if !r.Fetched {
			continue
		}
		key := canonicalKey(r.URL)
		if r.RequestURL != "" {
			if ru, err := url.Parse(r.RequestURL); err == nil && cfg.scope.allows(ru) {
				if rk := canonicalKey(ru); rk != key {
					cfg.col.addAlias(rk, key)
				}
			}
		}
		if cfg.col.hasResource(key) {
			continue
		}
		if r.BodyPath == "" || r.BodyErr != nil {
			reason := r.BodyErrString()
			if reason == "" {
				reason = "response body was not saved"
			}
			cfg.col.noteFailure(failure{URL: r.URL.String(), Reason: reason, Kind: r.Type})
			continue
		}
		cfg.col.addResource(&resource{
			Key: key, URL: r.URL, FinalURL: r.URL, RequestedURL: r.RequestURL,
			Type: r.Type, MimeType: r.MimeType, Status: r.Status, Headers: r.Headers,
			BodyPath: r.BodyPath, BodySize: r.BodySize, Digest: r.Digest,
		}, false)
	}
	return out
}

func (r capturedResponse) BodyErrString() string {
	if r.BodyErr != nil {
		return r.BodyErr.Error()
	}
	if r.Status >= 400 {
		return fmt.Sprintf("HTTP %d", r.Status)
	}
	return ""
}

func cloneHeaders(m map[string]string) map[string]string {
	if m == nil {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func runCrawl(ctx context.Context, opts Options) (*collector, *crawlConfig, error) {
	start, err := cleanPageURL(opts.StartURL)
	if err != nil {
		return nil, nil, fmt.Errorf("invalid -url: %w", err)
	}
	policy := newRequestPolicy(start)
	if err := policy.checkURL(ctx, start); err != nil {
		return nil, nil, fmt.Errorf("invalid -url: %w", err)
	}
	sc := policy.scope
	col := newCollector(sc)
	dir, err := os.MkdirTemp("", "siteexport-*")
	if err != nil {
		return nil, nil, fmt.Errorf("cannot create temporary directory: %w", err)
	}
	col.dir = dir
	success := false
	defer func() {
		if !success {
			col.cleanup()
		}
	}()
	robots := robotsRules{}
	if !opts.IgnoreRobots {
		client := newPolicyClient(policy, 15*time.Second)
		robots = fetchRobots(client, start, opts.UserAgent)
		if robots.disallow {
			return nil, nil, fmt.Errorf("robots.txt forbids this site (use -ignore-robots to export your own site anyway)")
		}
		if !robots.allows(oldPathAndQuery(start)) {
			return nil, nil, fmt.Errorf("robots.txt disallows the start URL %s (use -ignore-robots)", start.String())
		}
	}
	cfg := &crawlConfig{opts: opts, scope: sc, col: col, robots: robots}

	allocOpts := append([]chromedp.ExecAllocatorOption{}, chromedp.DefaultExecAllocatorOptions[:]...)
	allocOpts = append(allocOpts, chromedp.UserAgent(opts.UserAgent), chromedp.Flag("window-size", "1440,900"))
	if opts.Chrome != "" {
		allocOpts = append(allocOpts, chromedp.ExecPath(opts.Chrome))
	}
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(), allocOpts...)
	defer allocCancel()
	baseCtx, baseCancel := chromedp.NewContext(allocCtx)
	defer baseCancel()
	// The first Run allocates the browser. Later contexts are tabs of that browser.
	if _, err := chromedp.Run(baseCtx, func(ctx context.Context, t *chromedp.Target) (struct{}, error) {
		_, err := cdp.Call(ctx, t, page.GetFrameTree, cdp.Empty{})
		return struct{}{}, err
	}); err != nil {
		return nil, nil, fmt.Errorf("cannot start Chrome: %w", err)
	}

	delay, capped := crawlDelayFor(opts.Delay, robots.crawlDelay)
	col.noteCrawlDelay(delay, robots.crawlDelay, capped)
	p := &pacer{delay: delay}
	dl := newDownloader(opts, policy, col.dir)
	workers := opts.Concurrency
	if workers < 1 {
		workers = 1
	}
	workerList := make([]*worker, 0, workers)
	for i := 0; i < workers; i++ {
		w, err := newWorker(baseCtx, opts, policy, col, dl, p)
		if err != nil {
			for _, x := range workerList {
				x.cancel()
			}
			return nil, nil, fmt.Errorf("cannot open browser tab: %w", err)
		}
		workerList = append(workerList, w)
	}
	defer func() {
		for _, w := range workerList {
			w.cancel()
		}
	}()

	jobs := make(chan queueItem)
	results := make(chan workerResult)
	var wg sync.WaitGroup
	for _, w := range workerList {
		wg.Add(1)
		go func(w *worker) {
			defer wg.Done()
			for item := range jobs {
				pc, err := w.capturePage(item.URL)
				if err != nil {
					col.noteFailure(failure{URL: item.URL, Reason: err.Error(), Kind: "document"})
					results <- workerResult{URL: item.URL, Depth: item.Depth, Err: err}
					continue
				}
				res := cfg.processOutcome(item, pc)
				results <- res
			}
		}(w)
	}

	startKey := canonicalKey(start)
	queue := []queueItem{{URL: start.String(), Depth: 0}}
	seen := map[string]bool{startKey: true}
	skippedSeen := map[string]bool{}
	scheduled := 1
	inFlight := 0
	var fatal error

	enqueueLinks := func(baseDepth int, links []string) {
		for _, raw := range links {
			u, err := cleanPageURL(raw)
			if err != nil || !sc.allows(u) {
				if err == nil {
					if u != nil && (u.Scheme == "http" || u.Scheme == "https") {
						col.noteExternal(u, u.String())
					}
				}
				continue
			}
			key := canonicalKey(u)
			if seen[key] {
				continue
			}
			cleanURL := u.String()
			if !looksLikePage(u) {
				if !skippedSeen[key] {
					skippedSeen[key] = true
					col.noteSkipped(cleanURL, "not an HTML page")
				}
				continue
			}
			if !opts.IgnoreRobots && !robots.allows(oldPathAndQuery(u)) {
				if !skippedSeen[key] {
					skippedSeen[key] = true
					col.noteSkipped(cleanURL, "disallowed by robots.txt")
				}
				continue
			}
			if baseDepth+1 > opts.MaxDepth {
				if !skippedSeen[key] {
					skippedSeen[key] = true
					col.noteSkipped(cleanURL, "depth limit")
				}
				col.noteLimit(fmt.Sprintf("depth limit (%d) reached; deeper links were not crawled", opts.MaxDepth))
				continue
			}
			if scheduled >= opts.MaxPages {
				if !skippedSeen[key] {
					skippedSeen[key] = true
					col.noteSkipped(cleanURL, "page limit")
				}
				col.noteLimit(fmt.Sprintf("page limit (%d) reached; more links were not crawled", opts.MaxPages))
				continue
			}
			seen[key] = true
			scheduled++
			queue = append(queue, queueItem{URL: cleanURL, Depth: baseDepth + 1})
		}
	}

	for len(queue) > 0 || inFlight > 0 {
		var sendCh chan queueItem
		var next queueItem
		if len(queue) > 0 && inFlight < workers && fatal == nil {
			sendCh = jobs
			next = queue[0]
		}
		select {
		case <-ctx.Done():
			fatal = ctx.Err()
			queue = nil
		case sendCh <- next:
			queue = queue[1:]
			inFlight++
		case res := <-results:
			inFlight--
			col.noteInteractions(res.Interactions)
			if res.Err != nil && res.Depth == 0 {
				fatal = res.Err
			}
			if fatal == nil {
				enqueueLinks(res.Depth, res.Links)
			}
		}
		if fatal != nil {
			queue = nil
			if inFlight == 0 {
				break
			}
		}
	}
	close(jobs)
	wg.Wait()
	close(results)
	if fatal != nil {
		return nil, nil, fatal
	}
	success = true
	return col, cfg, nil
}
