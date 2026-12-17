// Package webui serves the panel's single-page application.
//
// Release builds use the build tag "webui" and embed web/dist (copied to internal/webui/dist by
// `make web`). Builds without the tag serve a minimal page explaining how to build the UI, so
// the Go code can be built and tested without Node.js.
package webui

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// Handler serves static assets and falls back to index.html for client-side routes
// (paths without a file extension). Unknown asset paths return 404.
func Handler() http.Handler {
	return handler(assets())
}

func handler(fsys fs.FS) http.Handler {
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := path.Clean("/" + r.URL.Path)
		if p == "/" || path.Ext(p) == "" {
			serveIndex(w, r, fsys)
			return
		}
		if _, err := fs.Stat(fsys, strings.TrimPrefix(p, "/")); err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(p, "/assets/") {
			// Vite emits content-hashed file names under /assets/.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}

func serveIndex(w http.ResponseWriter, r *http.Request, fsys fs.FS) {
	b, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		http.Error(w, "panel UI missing", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(b)
}
