package policy

import "testing"

func TestCacheClass(t *testing.T) {
	cases := map[string]string{
		"/assets/app.3f9a1c2b.js":       CacheImmutable,
		"/assets/main-B7xQ2k9a.css":     CacheImmutable,
		"/chunk.abcdef0123456789.mjs":   CacheImmutable,
		"/index.html":                   CacheRevalidate,
		"/page.3f9a1c2b.html":           CacheRevalidate,
		"/css/style.css":                CacheRevalidate,
		"/js/jquery-3.7.1.min.js":       CacheRevalidate,
		"/img/logo-dark.png":            CacheRevalidate,
		"/js/deadbeef.js":               CacheRevalidate, // whole name, not a segment
		"/fonts/OpenSans-Regular.woff2": CacheRevalidate,
		"/img/photo-20240101.jpg":       CacheRevalidate, // a date, not a hash
		"/js/vendor.bundle.js":          CacheRevalidate,
		"/js/analytics-trackingcode.js": CacheRevalidate,
	}
	for p, want := range cases {
		if got := CacheClass(p); got != want {
			t.Errorf("%s: %s, want %s", p, got, want)
		}
	}
}

func TestMIMEAndCompressible(t *testing.T) {
	if MIMEType("/A/INDEX.HTML") != "text/html; charset=utf-8" {
		t.Fatal("html type")
	}
	if MIMEType("/x.asp") != "" {
		t.Fatal("unknown extension must have no type")
	}
	if !Compressible(MIMEType("/a.svg")) || Compressible(MIMEType("/a.woff2")) || Compressible(MIMEType("/a.png")) {
		t.Fatal("compressible table wrong")
	}
}
