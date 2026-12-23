package control

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSiteOwnerEmailAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	create := func(domain, email, notice string) *struct {
		Site struct {
			ID          string `json:"id"`
			OwnerEmail  string `json:"owner_email"`
			OwnerNotice bool   `json:"owner_notice"`
		} `json:"site"`
	} {
		t.Helper()
		fields := map[string]string{"name": "Owner", "domain": domain, "expires_on": "2030-01-01", "owner_email": email}
		if notice != "" {
			fields["owner_notice"] = notice
		}
		rec := e.multipart("POST", "/api/sites", cookie, csrf, fields, zipBytes(t, map[string]string{"index.html": "<h1>Owner</h1>"}))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", domain, rec.Code, rec.Body.String())
		}
		var out struct {
			Site struct {
				ID          string `json:"id"`
				OwnerEmail  string `json:"owner_email"`
				OwnerNotice bool   `json:"owner_notice"`
			} `json:"site"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return &out
	}
	// Validation refuses bad addresses and a notice without an address before creating the site.
	for i, fields := range []map[string]string{
		{"name": "Bad", "domain": "bad.example.com", "expires_on": "2030-01-01", "owner_email": "not-an-email"},
		{"name": "Bad", "domain": "bad2.example.com", "expires_on": "2030-01-01", "owner_email": "", "owner_notice": "true"},
	} {
		rec := e.multipart("POST", "/api/sites", cookie, csrf, fields, zipBytes(t, map[string]string{"index.html": "<h1>Bad</h1>"}))
		want := []string{"site.invalid_owner_email", "site.owner_email_required"}[i]
		if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != want {
			t.Fatalf("invalid create %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}

	out := create("owner.example.com", "owner@example.com", "")
	if out.Site.OwnerEmail != "owner@example.com" || out.Site.OwnerNotice {
		t.Fatalf("created: %+v", out.Site)
	}
	patch := func(body string) *httptest.ResponseRecorder {
		version := e.siteDetailsVersion(t, cookie, out.Site.ID)
		return e.do(req{method: "PATCH", path: "/api/sites/" + out.Site.ID, cookie: cookie, csrf: csrf, origin: origin, body: withVersion(body, "details_version", version)})
	}
	var patched struct {
		Site struct {
			OwnerEmail  string `json:"owner_email"`
			OwnerNotice bool   `json:"owner_notice"`
		} `json:"site"`
	}
	rec := patch(`{"owner_notice":true}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch notice: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.Site.OwnerEmail != "owner@example.com" || !patched.Site.OwnerNotice {
		t.Fatalf("patched: %+v", patched.Site)
	}
	if rec := patch(`{"owner_email":"bad"}`); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "site.invalid_owner_email" {
		t.Fatalf("invalid email patch: %d %s", rec.Code, rec.Body.String())
	}
	if rec := patch(`{"owner_email":""}`); rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "site.owner_email_required" {
		t.Fatalf("clear email patch: %d %s", rec.Code, rec.Body.String())
	}
	rec = patch(`{"owner_email":"","owner_notice":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear both: %d %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patched)
	if patched.Site.OwnerEmail != "" || patched.Site.OwnerNotice {
		t.Fatalf("after clear: %+v", patched.Site)
	}
	if rec := e.do(req{method: "GET", path: "/api/sites/" + out.Site.ID, cookie: cookie}); rec.Code != http.StatusOK || !json.Valid(rec.Body.Bytes()) {
		t.Fatalf("get site: %d", rec.Code)
	}
}
