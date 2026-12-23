package control

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/netip"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/fetch"
	"github.com/badursun/zerostack-hosting-panel/internal/gitsrc"
)

func TestUploadProgressStore(t *testing.T) {
	t.Parallel()
	var s uploadProgressStore
	entry, progress := s.start("abc-123")
	progress(3, 10)
	v, ok := s.get("abc-123")
	if !ok || v.Done != 3 || v.Total != 10 || !v.Running {
		t.Fatalf("running view: %+v %v", v, ok)
	}
	s.finish("abc-123", entry)
	v, ok = s.get("abc-123")
	if !ok || v.Running || v.Done != 3 || v.Total != 10 {
		t.Fatalf("finished view: %+v %v", v, ok)
	}
	// Expired entries are not served.
	s.mu.Lock()
	entry.expiresAt = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if _, ok := s.get("abc-123"); ok {
		t.Fatal("expired progress entry still returned")
	}
	if _, ok := s.get("missing"); ok {
		t.Fatal("unknown progress id returned")
	}
}

func TestUploadProgressEndpointAndHeaderWiring(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := "11111111-2222-3333-4444-555555555555"
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"name": "Progress", "domain": "progress.example.com", "expires_on": "2030-01-01"} {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "site.zip")
	_, _ = fw.Write(zipBytes(t, map[string]string{"index.html": "x", "a.txt": "y"}))
	_ = mw.Close()
	r := httptest.NewRequest(http.MethodPost, "/api/sites", &body)
	r.Host = panelHost
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("X-Progress-Id", id)
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("create with progress header: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/progress/" + id, cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("progress endpoint: %d %s", rec.Code, rec.Body.String())
	}
	var v uploadProgressView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Running || v.Total != 2 || v.Done != 2 {
		t.Fatalf("progress response: %s (%v)", rec.Body.String(), err)
	}
	rec = e.do(req{method: "GET", path: "/api/progress/unknown-id", cookie: cookie})
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), `"code":"request.not_found"`) {
		t.Fatalf("unknown progress: %d %s", rec.Code, rec.Body.String())
	}
	// Progress endpoint requires a session.
	rec = e.do(req{method: "GET", path: "/api/progress/" + id})
	if rec.Code != 401 {
		t.Fatalf("anonymous progress: %d %s", rec.Code, rec.Body.String())
	}
}

func TestUploadProgressFromURLHeaderWiring(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	zipSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(zipBytes(t, map[string]string{"site/index.html": "x", "site/a.txt": "y"}))
	}))
	defer zipSrv.Close()
	e.s.fetcher = fetch.NewWith(64<<20, func(netip.Addr) bool { return true })
	e.s.fetcher.AllowHTTP = true
	id := "url-progress-123"
	r := httptest.NewRequest(http.MethodPost, "/api/sites/from-url", strings.NewReader(
		`{"name":"U","domain":"u.example.com","expires_on":"2030-01-01","url":"`+zipSrv.URL+`/site.zip"}`))
	r.Host = panelHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("X-Progress-Id", id)
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("from-url with progress header: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/progress/" + id, cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("from-url progress: %d %s", rec.Code, rec.Body.String())
	}
	var v uploadProgressView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Running || v.Total != 2 || v.Done != 2 {
		t.Fatalf("from-url progress response: %s (%v)", rec.Body.String(), err)
	}
}

func TestUploadProgressFromGitHeaderWiring(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	e := newEnv(t)
	cookie, csrf := e.login()
	srv := httptest.NewTLSServer(&cgi.Handler{Path: gitBin, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + bareRepo(t, gitBin), "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	defer gitsrc.UseTestTLS(srv.Client().Transport.(*http.Transport).TLSClientConfig)()
	id := "git-progress-123"
	body := `{"name":"G","domain":"g.example.com","expires_on":"2030-01-01","source":{"repo":"` + srv.URL + `/repo.git","branch":"main","subdir":"public"}}`
	r := httptest.NewRequest(http.MethodPost, "/api/sites/from-git", strings.NewReader(body))
	r.Host = panelHost
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("X-Progress-Id", id)
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 201 {
		t.Fatalf("from-git with progress header: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/progress/" + id, cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("from-git progress: %d %s", rec.Code, rec.Body.String())
	}
	var v uploadProgressView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || v.Running || v.Total != 1 || v.Done != 1 {
		t.Fatalf("from-git progress response: %s (%v)", rec.Body.String(), err)
	}
}
