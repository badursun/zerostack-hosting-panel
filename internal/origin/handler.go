package origin

import (
	"crypto/subtle"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
)

// maxNotFoundPage caps a site's own 404.html, which is read into memory.
const maxNotFoundPage = 512 << 10

// Handler serves every site from the current snapshot.
type Handler struct {
	used   usedLinks // preview links already opened (each works once)
	drafts draftSites
	snap   atomic.Pointer[snapshot]
	files  *content.Reader
	pages  *pages
	log    *slog.Logger
	counts counters
}

func (h *Handler) current() *snapshot {
	if s := h.snap.Load(); s != nil {
		return s
	}
	return emptySnapshot
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	snap := h.current()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.pages.write(w, r, pageMethodNotAllowed, snap.publicLang)
		return
	}
	host, ok := normalizeHost(r.Host)
	if ok && snap.previewHost != "" && host == snap.previewHost {
		h.servePreview(w, r, snap)
		return
	}
	ref, found := snap.hosts[host]
	if !ok || !found {
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	probe := false
	if snap.probeToken != "" {
		t := r.Header.Get(manifest.ProbeHeader)
		probe = t != "" && subtle.ConstantTimeCompare([]byte(t), []byte(snap.probeToken)) == 1
	}
	// The panel's own checks and load tests are not visitors.
	if sw, ok := w.(*statusWriter); ok && ref.site != nil && !probe {
		sw.site = ref.site.traffic
	}
	if ref.redirectTo != "" {
		redirect(w, r, "https://"+ref.redirectTo+r.URL.RequestURI(), http.StatusMovedPermanently)
		return
	}
	s := ref.site
	if s != nil && probe {
		w.Header().Set(manifest.SiteHeader, s.id)
	}
	if s != nil {
		if m := s.maintenance; m != nil {
			now := time.Now()
			if m.Until == nil || now.Before(*m.Until) {
				retry := int64(3600)
				if m.Until != nil {
					if rem := m.Until.Sub(now); rem > 0 {
						retry = int64((rem + time.Second - 1) / time.Second)
					}
					if retry < 1 {
						retry = 1
					}
				}
				h.serveHolding(w, r, snap, s, holding.ModeMaintenance, retry)
				return
			}
			// The end time passed: the site is back without waiting for control to rewrite
			// the manifest.
			if s.index == nil {
				h.pages.write(w, r, pageUnavailable, snap.publicLang)
				return
			}
			h.serveSite(w, r, snap, s, false)
			return
		}
		if s.state != manifest.StateActive {
			h.serveHolding(w, r, snap, s, holding.ModeSuspended, 3600)
			return
		}
	}
	if s == nil || s.index == nil {
		h.pages.write(w, r, pageUnavailable, snap.publicLang)
		return
	}
	h.serveSite(w, r, snap, s, false)
}

// serveHolding answers a suspended or maintenance site with its holding page: 503,
// Retry-After and no-store, built from the manifest and the logo in the content store. The
// language follows the public pages setting or the visitor's Accept-Language for "auto".
func (h *Handler) serveHolding(w http.ResponseWriter, r *http.Request, snap *snapshot, s *site, mode string, retryAfter int64) {
	// Nobody sees the site now, and these answers are no failures of the server.
	if sw, ok := w.(*statusWriter); ok {
		sw.site = nil
	}
	lang := snap.publicLang
	vary := false
	if lang == "auto" {
		lang = chooseLanguage(r.Header.Get("Accept-Language"), h.pages.langs, i18n.Source)
		vary = true
	}
	if !slices.Contains(h.pages.langs, lang) {
		lang = i18n.Source
	}
	page := snap.holdingPage
	if s.holding != nil {
		page = *s.holding
	}
	logoURI := ""
	if page.Logo != nil {
		logoURI = snap.logos[page.Logo.SHA256]
	}
	body := holding.Render(holding.RenderOptions{Lang: lang, Mode: mode, Page: page, Contact: snap.contact, LogoDataURI: logoURI})
	hdr := w.Header()
	if vary {
		hdr.Add("Vary", "Accept-Language")
	}
	hdr.Set("Content-Type", "text/html; charset=utf-8")
	hdr.Set("Content-Language", lang)
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	hdr.Set("Cache-Control", "no-store")
	hdr.Set("Retry-After", strconv.FormatInt(retryAfter, 10))
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusServiceUnavailable)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// serveSite answers a request for one site: path checks, redirects, files, 404.
// private marks preview responses (never cached, never indexed).
func (h *Handler) serveSite(w http.ResponseWriter, r *http.Request, snap *snapshot, s *site, private bool) {
	p, canonical, ok := cleanPath(r)
	if !ok {
		h.pages.write(w, r, pageBadRequest, snap.publicLang)
		return
	}
	if p != canonical {
		redirect(w, r, withQuery(canonical, r.URL.RawQuery), http.StatusMovedPermanently)
		return
	}
	// A rule for this query (an old page.asp?id=5, parameters in any order) goes before the rules
	// for the path. Only a path that has such a rule builds the key: other requests with a query
	// cost one map lookup, requests without one nothing.
	queryRule := r.URL.RawQuery != "" && s.queryPaths != nil && s.queryPaths[strings.ToLower(p)]
	if queryRule {
		if rule, ok := s.queryRedirect(p, r.URL.RawQuery, nil); ok {
			follow(w, r, rule)
			return
		}
	}
	if rule, ok := s.redirects[p]; ok {
		follow(w, r, rule)
		return
	}

	files := s.index.Files
	lookup := p
	if strings.HasSuffix(p, "/") {
		lookup = p + "index.html"
	}
	if e, ok := files[lookup]; ok {
		h.serveEntry(w, r, s, e, http.StatusOK, snap.publicLang, private)
		return
	}
	// An extensionless address (/about) is served from its .html file, so an exported site keeps its
	// addresses; one more lookup, and only on a miss.
	if file := content.HTMLFile(p); file != "" {
		if e, ok := files[file]; ok {
			h.serveEntry(w, r, s, e, http.StatusOK, snap.publicLang, private)
			return
		}
	}
	if !strings.HasSuffix(p, "/") {
		if _, ok := files[p+"/index.html"]; ok {
			redirect(w, r, withQuery(p+"/", r.URL.RawQuery), http.StatusMovedPermanently)
			return
		}
	}
	// Not there as it is written. Addresses from a Windows server often differ in upper and lower case.
	folded := s.folded()
	if queryRule {
		if rule, ok := s.queryRedirect(p, r.URL.RawQuery, folded); ok {
			follow(w, r, rule)
			return
		}
	}
	if rule, ok := s.redirects[folded.Redirect(p)]; ok {
		follow(w, r, rule)
		return
	}
	if actual := folded.File(p); actual != "" && actual != p {
		redirect(w, r, withQuery((&url.URL{Path: actual}).EscapedPath(), r.URL.RawQuery), http.StatusMovedPermanently)
		return
	}
	if e, ok := files["/404.html"]; ok && e.ServedSize() <= maxNotFoundPage {
		h.serveEntry(w, r, s, e, http.StatusNotFound, snap.publicLang, private)
		return
	}
	h.pages.write(w, r, pageNotFound, snap.publicLang)
}

// queryRedirect finds the rule for an old address with this query, else the one for the query
// without tracking parameters: shared links carry a ?fbclid=… the old address never had. With
// folded, upper and lower case do not count.
func (s *site) queryRedirect(p, query string, folded *content.Folded) (content.Redirect, bool) {
	find := func(q string) (content.Redirect, bool) {
		key := p + "?" + content.SortQuery(q)
		if folded != nil {
			key = folded.Redirect(key)
		}
		rule, ok := s.redirects[key]
		return rule, ok
	}
	if rule, ok := find(query); ok {
		return rule, true
	}
	if clean := content.WithoutTracking(query); clean != query && clean != "" {
		return find(clean)
	}
	return content.Redirect{}, false
}

// normalizeHost lowercases, strips the port and a trailing dot. ok is false for hosts that
// cannot be a published domain (IP literals, garbage).
func normalizeHost(hostport string) (string, bool) {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	return host, manifest.ValidHost(host)
}

// cleanPath validates the request path. It returns the decoded path, its canonical form
// and ok=false for requests that must be rejected (traversal, NUL, backslash, encoded
// slashes, invalid UTF-8, control characters).
func cleanPath(r *http.Request) (decoded, canonical string, ok bool) {
	raw := r.URL.EscapedPath()
	lower := strings.ToLower(raw)
	if strings.Contains(lower, "%2f") || strings.Contains(lower, "%5c") || strings.Contains(lower, "%00") {
		return "", "", false
	}
	p := r.URL.Path
	if p == "" || p[0] != '/' || !utf8.ValidString(p) || strings.ContainsRune(p, '\\') {
		return "", "", false
	}
	for _, c := range p {
		if c < 0x20 || c == 0x7f {
			return "", "", false
		}
	}
	for seg := range strings.SplitSeq(p, "/") {
		if seg == ".." {
			return "", "", false
		}
	}
	c := path.Clean(p)
	if strings.HasSuffix(p, "/") && c != "/" {
		c += "/"
	}
	return p, c, true
}

// follow answers with the target of a redirect rule; the query goes along unless the rule has
// one, in its target or in the old address it matched.
func follow(w http.ResponseWriter, r *http.Request, rule content.Redirect) {
	target := rule.To
	if !strings.Contains(target, "?") && !strings.Contains(rule.From, "?") {
		target = withQuery(target, r.URL.RawQuery)
	}
	redirect(w, r, target, rule.Code)
}

func withQuery(target, rawQuery string) string {
	if rawQuery == "" {
		return target
	}
	return target + "?" + rawQuery
}

func redirect(w http.ResponseWriter, r *http.Request, location string, code int) {
	h := w.Header()
	h.Set("Location", location)
	h.Set("Cache-Control", "no-cache")
	h.Set("Content-Length", "0")
	w.WriteHeader(code)
}

func (h *Handler) serveEntry(w http.ResponseWriter, r *http.Request, s *site, e *content.Entry, status int, lang string, private bool) {
	cacheControl := policy.CacheControl(e.Cache)
	if private {
		cacheControl = "private, no-store"
	}
	hdr := w.Header()
	hdr.Set("X-Content-Type-Options", "nosniff")
	if hdr.Get("Referrer-Policy") == "" {
		hdr.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	hdr.Set("X-Frame-Options", "SAMEORIGIN")
	encodings := e.ServedEnc()
	if len(encodings) > 0 {
		hdr.Set("Vary", "Accept-Encoding")
	}

	// Ranges are only offered on the identity representation.
	enc := ""
	if r.Header.Get("Range") == "" {
		enc = chooseEncoding(r.Header.Get("Accept-Encoding"), encodings)
	}
	// A matching If-None-Match is answered from the index alone, without opening the file.
	if status == http.StatusOK {
		tag := e.ServedETag()
		if enc != "" {
			tag = e.ServedEncodedETag(enc)
		}
		if inm := r.Header.Get("If-None-Match"); inm != "" && etagMatches(inm, tag) {
			hdr.Set("ETag", tag)
			hdr.Set("Cache-Control", cacheControl)
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	var f *os.File
	var err error
	if enc != "" {
		if f, err = h.files.OpenServedDerived(s.id, e, enc); err != nil {
			h.log.Warn("derivative unavailable, serving identity", "site", s.id, "sha256", e.SHA256, "enc", enc, "error", err)
			enc = ""
		}
	}
	if enc == "" {
		if f, err = h.files.OpenServed(s.id, e); err != nil {
			h.log.Error("object unavailable", "site", s.id, "sha256", e.SHA256, "error", err)
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, content.ErrMismatch) {
				h.pages.write(w, r, pageUnavailable, lang)
				return
			}
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		h.log.Error("opened file unavailable", "site", s.id, "sha256", e.SHA256, "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	size := st.Size()

	hdr.Set("Content-Type", e.Type)
	if enc != "" {
		hdr.Set("Content-Encoding", enc)
		hdr.Set("ETag", e.ServedEncodedETag(enc))
		// http.ServeContent leaves Content-Length to the caller for encoded content.
		// Take it from the opened file: an older generation (or a rollback) may hold an
		// index whose derivative size predates an Optimize run that recompressed it.
		hdr.Set("Content-Length", strconv.FormatInt(size, 10))
	} else {
		hdr.Set("ETag", e.ServedETag())
	}

	if status != http.StatusOK {
		hdr.Set("Cache-Control", "no-cache")
		hdr.Set("Content-Length", strconv.FormatInt(size, 10))
		w.WriteHeader(status)
		if r.Method != http.MethodHead {
			_, _ = io.Copy(w, f)
		}
		return
	}
	hdr.Set("Cache-Control", cacheControl)
	http.ServeContent(w, r, "", e.MTime, f)
}

// etagMatches implements the weak comparison of If-None-Match (RFC 9110 §13.1.2).
func etagMatches(header, etag string) bool {
	want := strings.TrimPrefix(etag, "W/")
	for part := range strings.SplitSeq(header, ",") {
		t := strings.TrimSpace(part)
		if t == "*" || strings.TrimPrefix(t, "W/") == want {
			return true
		}
	}
	return false
}

// previewClearSiteData is what opening a preview link wipes on the preview origin; cookies stay
// (the new preview cookie is set in the same answer). Not "cache": every preview answer is
// private, no-store, so nothing of the preview host is in the HTTP cache, and Chrome clears that
// directive by walking its whole disk cache. With a full cache that made opening a preview take
// 5 to 30 seconds (measured with ~4,000 cached entries: 12.7 s and more, against 0.5 s without).
const previewClearSiteData = `"storage", "executionContexts"`

// servePreview handles the preview host (ADR-0010). /_zs/preview/<token> turns a signed link
// into a host-only cookie; every other path is served from the cookie's site, whatever its
// state, never cached and never indexed. Without a valid cookie nothing is served.
func (h *Handler) servePreview(w http.ResponseWriter, r *http.Request, snap *snapshot) {
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Service-Worker")), "script") {
		// Sites share the preview origin, so a worker registered by one site would see every
		// later previewed site. Preview pages and their files may not be worker scripts.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if rest, ok := strings.CutPrefix(r.URL.Path, preview.ThumbPath); ok {
		h.serveThumbnail(w, r, snap, rest)
		return
	}
	now := time.Now()
	if token, ok := strings.CutPrefix(r.URL.Path, preview.OpenPath); ok {
		site, exp, valid := preview.Verify(snap.previewKey, token, preview.PurposePreview, now)
		draft := ""
		if !valid {
			// A site agent's draft (ADR-0028): the link names the draft too.
			site, draft, exp, valid = preview.VerifyDraft(snap.previewKey, token, preview.PurposeDraft, now)
		}
		if !valid || snap.siteByID[site] == nil || !h.used.first(token, exp, now) {
			h.pages.write(w, r, pageNotFound, snap.publicLang)
			return
		}
		// The link is spent; the browser keeps its own cookie for the length of a preview.
		cookie := preview.Sign(snap.previewKey, site, preview.PurposeCookie, now.Add(preview.TTL))
		if draft != "" {
			cookie = preview.SignDraft(snap.previewKey, site, draft, preview.PurposeDraftCookie, now.Add(preview.TTL))
		}
		host, _ := normalizeHost(r.Host)
		// A new preview starts clean: what the previous site left on the shared preview origin
		// (storage, caches) is removed and its open tabs are reloaded, so they cannot read the
		// site opened now. Sent on the preview host only, never by the panel.
		w.Header().Set("Clear-Site-Data", previewClearSiteData)
		http.SetCookie(w, &http.Cookie{
			Name: preview.CookieName, Value: cookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode,
			// Secure everywhere except a plain-HTTP *.localhost development setup.
			Secure: !(r.TLS == nil && strings.HasSuffix(host, ".localhost")),
			MaxAge: int(preview.TTL.Seconds()),
		})
		w.Header().Set("Location", "/")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusFound)
		return
	}
	c, err := r.Cookie(preview.CookieName)
	if err != nil {
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	id, _, valid := preview.Verify(snap.previewKey, c.Value, preview.PurposeCookie, now)
	s := snap.siteByID[id]
	if !valid {
		if site, draft, _, ok := preview.VerifyDraft(snap.previewKey, c.Value, preview.PurposeDraftCookie, now); ok {
			valid, s = true, h.drafts.get(h.files, snap, site, draft)
		}
	}
	if !valid || s == nil {
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	if s.index == nil {
		h.pages.write(w, r, pageUnavailable, snap.publicLang)
		return
	}
	h.serveSite(w, r, snap, s, true)
}
