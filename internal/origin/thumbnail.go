package origin

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/preview"
)

// maxThumbText caps the HTML and CSS rewritten in memory for a thumbnail.
const maxThumbText = 2 << 20

// serveThumbnail serves a site for the small live picture in the panel (ADR-0016):
// /_zs/thumb/<token>/<path>. The token is in the path, not in a cookie, so a thumbnail never
// disturbs an open preview; root-relative links are rewritten to stay below the token. The
// document is sandboxed into an opaque origin, may be framed by the panel only and cannot
// call anything (no analytics hits from looking at the panel).
func (h *Handler) serveThumbnail(w http.ResponseWriter, r *http.Request, snap *snapshot, rest string) {
	token, _, _ := strings.Cut(rest, "/")
	id, _, valid := preview.Verify(snap.previewKey, token, preview.PurposeThumb, time.Now())
	s := snap.siteByID[id]
	// The panel asks right after publishing, before this process has read the new manifest:
	// try again in a moment instead of showing "not found" or the previous version.
	if want, err := strconv.ParseInt(r.URL.Query().Get("g"), 10, 64); valid && err == nil && (s == nil || s.gen < want) {
		w.Header().Set("Refresh", "1")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !valid || s == nil || s.index == nil {
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	prefix := preview.ThumbPath + token
	sub := new(http.Request)
	*sub = *r
	sub.URL = &url.URL{Path: strings.TrimPrefix(r.URL.Path, prefix), RawPath: strings.TrimPrefix(r.URL.RawPath, prefix)}
	_, canonical, ok := cleanPath(sub)
	if !ok {
		h.pages.write(w, r, pageBadRequest, snap.publicLang)
		return
	}
	p := canonical
	if strings.HasSuffix(p, "/") {
		p += "index.html"
	}
	e, found := s.index.Files[p]
	if !found {
		if _, dir := s.index.Files[p+"/index.html"]; dir {
			redirect(w, r, prefix+canonical+"/", http.StatusFound)
			return
		}
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	hdr := w.Header()
	// The sandboxed document has an opaque origin: fonts and modules need this.
	hdr.Set("Access-Control-Allow-Origin", "*")
	hdr.Set("Referrer-Policy", "no-referrer") // the address contains the token
	html := strings.HasPrefix(e.Type, "text/html")
	if html && e.ServedSize() > maxThumbText {
		// Never hand out a page without the sandbox below.
		h.pages.write(w, r, pageNotFound, snap.publicLang)
		return
	}
	if !html && (!strings.HasPrefix(e.Type, "text/css") || e.ServedSize() > maxThumbText) {
		h.serveEntry(w, r, s, e, http.StatusOK, snap.publicLang, true)
		return
	}
	body, err := h.readThumbText(s, e)
	if err != nil {
		h.log.Error("object unavailable", "site", s.id, "sha256", e.SHA256, "error", err)
		h.pages.write(w, r, pageUnavailable, snap.publicLang)
		return
	}
	var hosts []string
	for name, ref := range snap.hosts {
		if ref.site == s {
			hosts = append(hosts, name)
		}
	}
	body = rewriteRoot(body, prefix, hosts)
	if html {
		csp := "sandbox allow-scripts; default-src * data: blob: 'unsafe-inline' 'unsafe-eval'; connect-src 'none'; form-action 'none'"
		ancestors := snap.panelOrigin
		if ancestors == "" {
			ancestors = "'none'"
		}
		csp += "; frame-ancestors " + ancestors
		hdr.Set("Content-Security-Policy", csp)
	}
	hdr.Set("Content-Type", e.Type)
	hdr.Set("Content-Length", strconv.Itoa(len(body)))
	hdr.Set("Cache-Control", "private, no-store")
	hdr.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (h *Handler) readThumbText(s *site, e *content.Entry) ([]byte, error) {
	f, err := h.files.OpenServed(s.id, e)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxThumbText))
}

var (
	rootAttr   = regexp.MustCompile(`(?i)(\s(?:src|href|poster|data-src|data-bg)\s*=\s*["']?)/([^/])`)
	srcsetAttr = regexp.MustCompile(`(?i)\s(?:data-)?srcset\s*=\s*(?:"[^"]*"|'[^']*')`)
	srcsetItem = regexp.MustCompile(`(["',\s])/([^/])`)
	rootURL    = regexp.MustCompile(`(?i)(url\(\s*["']?)/([^/])`)
)

// rewriteRoot points root-relative addresses, and absolute ones on the site's own domains
// (which may not resolve yet), below prefix. Best effort: this only feeds a small picture.
func rewriteRoot(body []byte, prefix string, hosts []string) []byte {
	repl := []byte("${1}" + prefix + "/${2}")
	body = srcsetAttr.ReplaceAllFunc(body, func(m []byte) []byte { return srcsetItem.ReplaceAll(m, repl) })
	body = rootAttr.ReplaceAll(body, repl)
	body = rootURL.ReplaceAll(body, repl)
	for _, host := range hosts {
		for _, scheme := range []string{"https://", "http://"} {
			body = bytes.ReplaceAll(body, []byte(scheme+host+"/"), []byte(prefix+"/"))
		}
	}
	return body
}
