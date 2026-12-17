package webui

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":        {Data: []byte("<html>app</html>")},
		"assets/app-abc.js": {Data: []byte("js")},
		"favicon.svg":       {Data: []byte("<svg/>")},
	}
	h := handler(fsys)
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
