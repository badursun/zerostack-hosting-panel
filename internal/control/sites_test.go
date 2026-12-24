package control

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func zipBytes(t *testing.T, files map[string]string) []byte {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for n, b := range files {
		fw, _ := w.Create(n)
		fw.Write([]byte(b))
	}
	w.Close()
	return buf.Bytes()
}

func (e *env) multipart(method, path string, cookie *http.Cookie, csrf string, fields map[string]string, zipData []byte) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	if zipData != nil {
		fw, _ := mw.CreateFormFile("file", "site.zip")
		fw.Write(zipData)
	}
	mw.Close()
	r := httptest.NewRequest(method, path, &body)
	r.Host = panelHost
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	r.AddCookie(cookie)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

func TestSiteAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := zipBytes(t, map[string]string{"index.html": "<h1>hi</h1>", "x.asp": "<%%>"})

	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "Alpha", "domain": "https://alpha.example.com/", "expires_on": "2027-12-17"}, site)
	if rec.Code != 422 || errCode(t, rec) != "domain.not_bare" || !strings.Contains(rec.Body.String(), `"suggestion":"alpha.example.com"`) {
		t.Fatalf("bad domain: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "Alpha", "domain": "alpha.example.com", "expires_on": "2027-12-17"}, nil)
	if errCode(t, rec) != "upload.missing_file" {
		t.Fatalf("missing file: %s", rec.Body.String())
	}
	rec = e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "Alpha", "domain": "alpha.example.com", "expires_on": "2027-12-17"}, site)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Site struct {
			ID string `json:"id"`
		} `json:"site"`
		Report struct {
			Files        int `json:"files"`
			SkippedTotal int `json:"skipped_total"`
		} `json:"report"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	id := created.Site.ID
	if id == "" || created.Report.Files != 1 || created.Report.SkippedTotal != 1 {
		t.Fatalf("create response: %s", rec.Body.String())
	}

	rec = e.do(req{method: "GET", path: "/api/sites/" + id + "/files/text?path=/index.html", cookie: cookie})
	var text struct {
		File    struct{ ETag string } `json:"file"`
		Content string                `json:"content"`
	}
	json.Unmarshal(rec.Body.Bytes(), &text)
	if text.Content != "<h1>hi</h1>" || text.File.ETag == "" {
		t.Fatalf("read text: %s", rec.Body.String())
	}
	put := func(etag string) *httptest.ResponseRecorder {
		b, _ := json.Marshal(map[string]string{"content": "<h1>edited</h1>", "etag": etag})
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/files/text?path=/index.html", cookie: cookie, csrf: csrf, origin: origin, body: string(b)})
	}
	if rec := put(text.File.ETag); rec.Code != 200 {
		t.Fatalf("write: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(text.File.ETag); rec.Code != 409 || errCode(t, rec) != "files.conflict" {
		t.Fatalf("stale write: %d", rec.Code)
	}

	rec = e.do(req{method: "GET", path: "/api/sites/" + id + "/files/raw?path=/index.html", cookie: cookie})
	if !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download must be a sandboxed attachment: %v", rec.Header())
	}

	if rec := e.multipart("POST", "/api/sites/"+id+"/content", cookie, csrf, nil, site); errCode(t, rec) != "site.replace_confirmation" {
		t.Fatalf("replace without confirmation: %s", rec.Body.String())
	}
	if rec := e.multipart("POST", "/api/sites/"+id+"/content", cookie, csrf, map[string]string{"confirm": "replace-all"}, site); rec.Code != 200 {
		t.Fatalf("replace: %d %s", rec.Code, rec.Body.String())
	}

	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Alpha"}`}); errCode(t, rec) != "site.delete_active" {
		t.Fatalf("delete active: %s", rec.Body.String())
	}
	e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`})
	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Alpha"}`}); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + id, cookie: cookie}); rec.Code != 404 {
		t.Fatalf("deleted site: %d", rec.Code)
	}

	// Every mutation is audited without file contents.
	rec = e.do(req{method: "GET", path: "/api/audit?limit=50", cookie: cookie})
	for _, action := range []string{"site.create", "file.write", "site.replace_content", "site.state", "site.delete"} {
		if !strings.Contains(rec.Body.String(), `"action":"`+action+`"`) {
			t.Errorf("audit lacks %s", action)
		}
	}
	if strings.Contains(rec.Body.String(), "edited") {
		t.Error("audit contains file content")
	}
}

func TestUploadLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.s.cfg.MaxUpload = 1024
	cookie, csrf := e.login()
	big := zipBytes(t, map[string]string{"index.html": strings.Repeat("random-ish content ", 400)})
	big = append(big, bytes.Repeat([]byte{0x42}, 4096)...)
	rec := e.multipart("POST", "/api/sites", cookie, csrf, map[string]string{"name": "A", "domain": "a.example.com", "expires_on": "2027-01-01"}, big)
	if errCode(t, rec) != "upload.too_large" {
		t.Fatalf("upload limit: %d %s", rec.Code, rec.Body.String())
	}
}

func TestSettingsPublicLanguage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin, body: `{"public_pages_language":"xx"}`}); rec.Code != 422 {
		t.Fatalf("invalid language: %d", rec.Code)
	}
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"public_pages_language":"auto"}`, "version", e.settingsVersion(t, cookie))}); rec.Code != 200 {
		t.Fatalf("set: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/settings", cookie: cookie}); !strings.Contains(rec.Body.String(), `"auto"`) {
		t.Fatalf("get: %s", rec.Body.String())
	}
}

// Empty lists are JSON arrays, never null (the UI relies on it).
func TestEmptyListsAreArrays(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, _ := e.login()
	for _, path := range []string{"/api/sites", "/api/account/sessions", "/api/audit?action=nothing."} {
		rec := e.do(req{method: "GET", path: path, cookie: cookie})
		if strings.Contains(rec.Body.String(), "null") {
			t.Errorf("%s: %s", path, rec.Body.String())
		}
	}
}

// A new site's form may carry its first redirect rules (the bulk import sends them from the
// export's site.json); bad ones refuse the site before it exists.
func TestCreateSiteWithRedirects(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := zipBytes(t, map[string]string{"index.html": "<h1>hi</h1>"})
	fields := func(domain, redirects string) map[string]string {
		return map[string]string{"name": "Legacy", "domain": domain, "expires_on": "2027-12-17", "redirects": redirects}
	}
	if rec := e.multipart("POST", "/api/sites", cookie, csrf, fields("legacy.example.com", `not json`), site); errCode(t, rec) != "request.invalid_form" {
		t.Fatalf("bad JSON: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.multipart("POST", "/api/sites", cookie, csrf, fields("legacy.example.com", `[{"from":"/a","to":"/a"}]`), site); errCode(t, rec) != "redirect.loop" {
		t.Fatalf("loop: %d %s", rec.Code, rec.Body.String())
	}
	huge := `[{"from":"/a","to":"/` + strings.Repeat("b", maxRedirectsField) + `"}]`
	if rec := e.multipart("POST", "/api/sites", cookie, csrf, fields("legacy.example.com", huge), site); errCode(t, rec) != "redirect.too_many" {
		t.Fatalf("huge list: %d %s", rec.Code, rec.Body.String())
	}
	rec := e.multipart("POST", "/api/sites", cookie, csrf, fields("legacy.example.com", `[{"from":"/default.asp","to":"/"}]`), site)
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Site struct{ ID string } `json:"site"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	rec = e.do(req{method: "GET", path: "/api/sites/" + created.Site.ID + "/redirects", cookie: cookie})
	if !strings.Contains(rec.Body.String(), `"from":"/default.asp","to":"/","code":301`) {
		t.Fatalf("redirects: %s", rec.Body.String())
	}
}
