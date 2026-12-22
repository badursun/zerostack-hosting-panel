package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":        {Data: []byte("<html>app</html>")},
		"assets/app-abc.js": {Data: []byte("js")},
		"favicon.svg":       {Data: []byte("<svg/>")},
	}
	h := handler(fsys, func(n string) string { return "style-src 'nonce-" + n + "'" })
	cases := []struct {
		path, cache string
		code        int
	}{
		{"/", "no-cache", 200},
		{"/sites/s_123", "no-cache", 200},
		{"/assets/app-abc.js", "public, max-age=31536000, immutable", 200},
		{"/favicon.svg", "no-cache", 200},
		{"/assets/missing.js", "", 404},
		{"/../../etc/passwd.txt", "", 404},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, c.path, nil))
		if rec.Code != c.code {
			t.Errorf("%s: code %d, want %d", c.path, rec.Code, c.code)
		}
		if c.cache != "" && rec.Header().Get("Cache-Control") != c.cache {
			t.Errorf("%s: cache %q, want %q", c.path, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
}

func TestIndexNonce(t *testing.T) {
	fsys := fstest.MapFS{"index.html": {Data: []byte(`<meta name="csp-nonce" content="%CSP_NONCE%">`)}}
	h := handler(fsys, func(n string) string { return "style-src 'nonce-" + n + "'" })
	seen := map[string]bool{}
	for range 3 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		csp := rec.Header().Get("Content-Security-Policy")
		nonce := strings.TrimSuffix(strings.TrimPrefix(csp, "style-src 'nonce-"), "'")
		if nonce == "" || !strings.Contains(rec.Body.String(), `content="`+nonce+`"`) || seen[nonce] {
			t.Fatalf("nonce not fresh or not in page: %q %q", csp, rec.Body.String())
		}
		seen[nonce] = true
	}
}
