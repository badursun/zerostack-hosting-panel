package control

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// withVersion adds a version field to a JSON object body used by existing tests.
func withVersion(body, field, value string) string {
	body = strings.TrimSpace(body)
	if !strings.HasSuffix(body, "}") {
		return body
	}
	inner := strings.TrimSpace(strings.TrimSuffix(body, "}"))
	if inner == "{" {
		return `{"` + field + `":` + strconv.Quote(value) + `}`
	}
	return inner + `,"` + field + `":` + strconv.Quote(value) + `}`
}

// version helpers read the current optimistic-concurrency version from the matching GET
// endpoint, the same way the panel does before a save.
func (e *env) getJSONMap(t *testing.T, cookie *http.Cookie, path string) map[string]any {
	t.Helper()
	rec := e.do(req{method: "GET", path: path, cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
	}
	return decodeBody(t, rec)
}

func (e *env) siteDetailsVersion(t *testing.T, cookie *http.Cookie, id string) string {
	t.Helper()
	site, _ := e.getJSONMap(t, cookie, "/api/sites/"+id)["site"].(map[string]any)
	v, _ := site["details_version"].(string)
	return v
}

func (e *env) redirectsVersion(t *testing.T, cookie *http.Cookie, id string) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/sites/"+id+"/redirects")["version"].(string)
	return v
}

func (e *env) formsVersion(t *testing.T, cookie *http.Cookie, id string) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/sites/"+id+"/forms")["version"].(string)
	return v
}

func (e *env) holdingVersion(t *testing.T, cookie *http.Cookie, id string) string {
	t.Helper()
	h, _ := e.getJSONMap(t, cookie, "/api/sites/"+id+"/holding")["holding"].(map[string]any)
	v, _ := h["version"].(string)
	return v
}

func (e *env) settingsVersion(t *testing.T, cookie *http.Cookie) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/settings")["version"].(string)
	return v
}

func (e *env) mailVersion(t *testing.T, cookie *http.Cookie) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/mail/settings")["version"].(string)
	return v
}

func (e *env) storageVersion(t *testing.T, cookie *http.Cookie) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/backups")["storage_version"].(string)
	return v
}

func (e *env) sourceVersion(t *testing.T, cookie *http.Cookie, id string) string {
	t.Helper()
	v, _ := e.getJSONMap(t, cookie, "/api/sites/"+id+"/source")["version"].(string)
	return v
}
