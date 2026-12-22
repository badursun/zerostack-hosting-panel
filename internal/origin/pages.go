package origin

import (
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

// Built-in pages are rendered once per language at startup: inline CSS, no external
// resources, nothing about the site or the panel, never cached.
type page struct {
	status int
	key    string // catalog key prefix, e.g. "public.unavailable"
}

var (
	pageBadRequest       = page{http.StatusBadRequest, "public.badrequest"}
	pageNotFound         = page{http.StatusNotFound, "public.notfound"}
	pageMethodNotAllowed = page{http.StatusMethodNotAllowed, "public.methodnotallowed"}
	pageUnavailable      = page{http.StatusServiceUnavailable, "public.unavailable"}
)

const pageTemplate = `<!doctype html><html lang="{lang}"><head><meta charset="utf-8">` +
	`<meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex">` +
	`<title>{title}</title><style>html{color-scheme:light dark}body{margin:0;min-height:100vh;display:grid;` +
	`place-items:center;font:16px/1.5 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;background:Canvas;` +
	`color:CanvasText}main{padding:2rem;max-width:32rem;text-align:center}h1{font-size:1.5rem;font-weight:600;` +
	`margin:0 0 .5rem}p{margin:0;opacity:.7}</style></head><body><main><h1>{title}</h1><p>{body}</p></main></body></html>`

type pages struct {
	langs    []string
	rendered map[string]map[string][]byte // lang → key → body
}

func newPages(c i18n.Catalogs) *pages {
	p := &pages{langs: c.Languages(), rendered: map[string]map[string][]byte{}}
	for _, lang := range p.langs {
		p.rendered[lang] = map[string][]byte{}
		for _, pg := range []page{pageBadRequest, pageNotFound, pageMethodNotAllowed, pageUnavailable} {
			body := strings.NewReplacer(
				"{lang}", html.EscapeString(lang),
				"{title}", html.EscapeString(c.T(lang, pg.key+".title")),
				"{body}", html.EscapeString(c.T(lang, pg.key+".body")),
			).Replace(pageTemplate)
			p.rendered[lang][pg.key] = []byte(body)
		}
	}
	return p
}

// write sends a built-in page. setting is the manifest's public page language ("auto" or a tag).
func (p *pages) write(w http.ResponseWriter, r *http.Request, pg page, setting string) {
	lang := setting
	h := w.Header()
	if setting == "auto" {
		lang = chooseLanguage(r.Header.Get("Accept-Language"), p.langs, i18n.Source)
		h.Add("Vary", "Accept-Language")
	}
	body, ok := p.rendered[lang][pg.key]
	if !ok {
		lang = i18n.Source
		body = p.rendered[lang][pg.key]
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", lang)
	h.Set("Content-Length", strconv.Itoa(len(body)))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	if pg.status == http.StatusMethodNotAllowed {
		h.Set("Allow", "GET, HEAD")
	}
	if pg.status == http.StatusServiceUnavailable {
		h.Set("Retry-After", "3600")
	}
	w.WriteHeader(pg.status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
