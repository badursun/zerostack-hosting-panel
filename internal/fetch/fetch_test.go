package fetch

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"8.8.8.8": true, "2606:4700::1": true, "127.0.0.1": false, "10.1.2.3": false, "192.168.0.1": false, // scan-private:allow
		"172.16.5.5": false, "169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false, // scan-private:allow
		"fd00::1": false, "fe80::1": false, "224.0.0.1": false, "::ffff:127.0.0.1": false, // scan-private:allow
	} {
		if got := Public(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
}

func code(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestDownloadPolicy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/site.zip":
			w.Write([]byte("PK-data"))
		case "/big.zip":
			w.Write([]byte(strings.Repeat("x", 2000)))
		case "/redirect":
			http.Redirect(w, r, "/site.zip", http.StatusFound)
		case "/to-ftp":
			http.Redirect(w, r, "ftp://example.com/x", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	ctx := context.Background()

	// The production policy refuses loopback even over http-allowed test mode.
	strict := New(1000)
	strict.AllowHTTP = true
	if _, err := strict.Download(ctx, srv.URL+"/site.zip", filepath.Join(dir, "a")); code(err) != "source.url_forbidden" {
		t.Fatalf("loopback allowed: %v", err)
	}
	for _, u := range []string{"ftp://example.com/x.zip", "file:///etc/passwd", "https://user:pw@example.com/x.zip", "not a url", "http://example.com/x.zip"} {
		if _, err := New(1000).Download(ctx, u, filepath.Join(dir, "b")); code(err) != "source.url_invalid" {
			t.Errorf("%s: %v", u, err)
		}
	}

	f := NewWith(1000, func(netip.Addr) bool { return true })
	f.AllowHTTP = true
	name, err := f.Download(ctx, srv.URL+"/redirect", filepath.Join(dir, "c"))
	if err != nil || !strings.HasSuffix(name, "/site.zip") {
		t.Fatalf("redirect: %q %v", name, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "c")); string(b) != "PK-data" {
		t.Fatal("content")
	}
	if _, err := f.Download(ctx, srv.URL+"/big.zip", filepath.Join(dir, "d")); code(err) != "source.too_large" {
		t.Fatalf("size limit: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "d")); !os.IsNotExist(err) {
		t.Fatal("partial download left behind")
	}
	if _, err := f.Download(ctx, srv.URL+"/to-ftp", filepath.Join(dir, "e")); err == nil {
		t.Fatal("redirect to another scheme followed")
	}
	if _, err := f.Download(ctx, srv.URL+"/missing", filepath.Join(dir, "f")); code(err) != "source.download_failed" {
		t.Fatalf("404: %v", err)
	}
}
