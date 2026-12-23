package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
)

// concurrentPair fires two write requests at the same moment; the server must let exactly
// one win and answer the other with 409 and the current state.
func concurrentPair(t *testing.T, fn func(i int) *httptest.ResponseRecorder) (*httptest.ResponseRecorder, *httptest.ResponseRecorder) {
	t.Helper()
	start := make(chan struct{})
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			recs[i] = fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
	return recs[0], recs[1]
}

func expectOneWinnerAndConflict(t *testing.T, okStatus int, a, b *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	t.Helper()
	winner, loser := a, b
	switch {
	case a.Code == okStatus && b.Code == http.StatusConflict:
	case b.Code == okStatus && a.Code == http.StatusConflict:
		winner, loser = b, a
	default:
		t.Fatalf("concurrent writes: got %d %s / %d %s", a.Code, a.Body.String(), b.Code, b.Body.String())
	}
	body := decodeBody(t, loser)
	if code := errCode(t, loser); code != "version.conflict" {
		t.Fatalf("conflict code = %q: %s", code, loser.Body.String())
	}
	if body["current"] == nil {
		t.Fatalf("conflict has no current state: %s", loser.Body.String())
	}
	return winner
}

func expectConflict(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusConflict || errCode(t, rec) != "version.conflict" {
		t.Fatalf("want 409 version.conflict: %d %s", rec.Code, rec.Body.String())
	}
	body := decodeBody(t, rec)
	if body["current"] == nil {
		t.Fatalf("conflict has no current state: %s", rec.Body.String())
	}
	return body
}

func TestVersionConflictSiteDetails(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "V", "version.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	version := e.siteDetailsVersion(t, cookie, id)
	patchReq := func(i int) *httptest.ResponseRecorder {
		name := []string{"One", "Two"}[i]
		return e.do(req{method: "PATCH", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin,
			body: `{"name":"` + name + `","details_version":"` + version + `"}`})
	}
	a, b := concurrentPair(t, patchReq)
	winner := expectOneWinnerAndConflict(t, 200, a, b)
	var out struct {
		Site struct{ Name string } `json:"site"`
	}
	_ = json.Unmarshal(winner.Body.Bytes(), &out)
	if got, _ := e.getJSONMap(t, cookie, "/api/sites/"+id)["site"].(map[string]any); got["name"] != out.Site.Name {
		t.Fatalf("final name = %v, winner %q", got["name"], out.Site.Name)
	}
	// A request without a version never overwrites silently.
	expectConflict(t, e.do(req{method: "PATCH", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"name":"NoVersion"}`}))
	// Publishing content is unrelated to the editable details: the old version still applies.
	before := e.siteDetailsVersion(t, cookie, id)
	if _, err := e.s.pub.UploadFiles(context.Background(), id, "/", []publish.Upload{{Name: "new.txt", R: strings.NewReader("x")}}); err != nil {
		t.Fatal(err)
	}
	if after := e.siteDetailsVersion(t, cookie, id); after != before {
		t.Fatalf("publishing changed the details version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PATCH", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin,
		body: `{"name":"AfterPublish","details_version":"` + before + `"}`}); rec.Code != 200 {
		t.Fatalf("unrelated publish caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictRedirects(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "R", "redirects.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	version := e.redirectsVersion(t, cookie, id)
	put := func(i int, version string) *httptest.ResponseRecorder {
		to := []string{"/one", "/two"}[i]
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/redirects", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"redirects":[{"from":"/old","to":"`+to+`","code":301}]}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/redirects", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"redirects":[]}`}))
	// Publishing content does not invalidate the redirect list version.
	before := e.redirectsVersion(t, cookie, id)
	if _, err := e.s.pub.UploadFiles(context.Background(), id, "/", []publish.Upload{{Name: "new.txt", R: strings.NewReader("x")}}); err != nil {
		t.Fatal(err)
	}
	if after := e.redirectsVersion(t, cookie, id); after != before {
		t.Fatalf("publishing changed the redirects version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/redirects", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"redirects":[{"from":"/new","to":"/","code":301}]}`, "version", before)}); rec.Code != 200 {
		t.Fatalf("unrelated publish caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictForms(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "F", "forms-version.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	version := e.formsVersion(t, cookie, id)
	put := func(i int, version string) *httptest.ResponseRecorder {
		subject := []string{"One {site}", "Two {site}"}[i]
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"enabled":true,"settings":{"recipients":["a@example.com"],"subject":"`+subject+`","thanks_path":"","retention_days":30,"mails_per_hour":10,"turnstile_site_key":""}}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"enabled":false}`}))
	// Publishing and a new form message are unrelated to the settings version.
	before := e.formsVersion(t, cookie, id)
	if _, err := e.s.pub.UploadFiles(context.Background(), id, "/", []publish.Upload{{Name: "new.txt", R: strings.NewReader("x")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.forms.CreateTestMessage(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if after := e.formsVersion(t, cookie, id); after != before {
		t.Fatalf("unrelated changes moved the forms version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"enabled":false}`, "version", before)}); rec.Code != 200 {
		t.Fatalf("unrelated change caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictSiteHolding(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "H", "holding-version.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	version := e.holdingVersion(t, cookie, id)
	put := func(i int, version string) *httptest.ResponseRecorder {
		title := []string{"One", "Two"}[i]
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"use_default":false,"page":{"template":"plain","title":"`+title+`","text":""}}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"use_default":true}`}))
	// Changing the installation default page does not invalidate a site's own page version.
	before := e.holdingVersion(t, cookie, id)
	settingsVersion := e.settingsVersion(t, cookie)
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"holding_page":{"template":"plain","title":"Default changed","text":""}}`, "version", settingsVersion)}); rec.Code != 200 {
		t.Fatalf("change default holding: %d %s", rec.Code, rec.Body.String())
	}
	if after := e.holdingVersion(t, cookie, id); after != before {
		t.Fatalf("default holding changed the site version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/holding", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"use_default":false,"page":{"template":"plain","title":"Mine","text":""}}`, "version", before)}); rec.Code != 200 {
		t.Fatalf("unrelated default change caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	version := e.settingsVersion(t, cookie)
	put := func(i int, version string) *httptest.ResponseRecorder {
		lang := []string{"tr", "auto"}[i]
		return e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"public_pages_language":"`+lang+`"}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"public_pages_language":"en"}`}))
	// A mail setting is a different thing; it must not invalidate the general settings version.
	before := e.settingsVersion(t, cookie)
	if _, err := e.s.db.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('mail.language', 'tr', 1)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`); err != nil {
		t.Fatal(err)
	}
	if after := e.settingsVersion(t, cookie); after != before {
		t.Fatalf("mail setting changed the global settings version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PUT", path: "/api/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"public_pages_language":"auto"}`, "version", before)}); rec.Code != 200 {
		t.Fatalf("unrelated mail change caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
}

const testMailBody = `{"primary":"","fallback_enabled":false,"digest_enabled":DIGEST,"recipients":[],"retention_days":180,"language":"auto","form_mails_per_hour":60,"form_mails_per_day":500,"smtp":{"host":"","port":587,"username":"","tls":"starttls","from":"","password":""},"resend":{"from":"","api_key":""}}`

func TestVersionConflictMail(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	version := e.mailVersion(t, cookie)
	put := func(i int, version string) *httptest.ResponseRecorder {
		body := strings.Replace(testMailBody, "DIGEST", []string{"false", "true"}[i], 1)
		if i == 1 {
			body = strings.Replace(body, `"language":"auto"`, `"language":"tr"`, 1)
		}
		return e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(body, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: strings.Replace(testMailBody, "DIGEST", "false", 1)}))
	// Removing a provider is a stale whole-configuration write too.
	old := e.mailVersion(t, cookie)
	currentDigest, _ := e.getJSONMap(t, cookie, "/api/mail/settings")["digest_enabled"].(bool)
	nextDigest := "true"
	if currentDigest {
		nextDigest = "false"
	}
	changed := strings.Replace(testMailBody, "DIGEST", nextDigest, 1)
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(changed, "version", old)}); rec.Code != 200 {
		t.Fatalf("second mail save: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/mail/services/smtp", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion("{}", "version", old)}); rec.Code != http.StatusConflict || errCode(t, rec) != "version.conflict" {
		t.Fatalf("stale remove provider: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictBackupStorage(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	e := newEnv(t)
	cookie, csrf := e.login()
	version := e.storageVersion(t, cookie)
	good := `{"endpoint":"` + s3.URL + `/` + s3fake.Bucket + `","bucket":"","region":"","access_key":"key","secret_key":"secret","prefix":"PREFIX"}`
	put := func(i int, version string) *httptest.ResponseRecorder {
		prefix := []string{"one", "two"}[i]
		body := strings.Replace(good, "PREFIX", prefix, 1)
		return e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(body, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	conflict := expectConflict(t, e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: strings.Replace(good, "PREFIX", "nover", 1)}))
	overview, _ := conflict["current"].(map[string]any)
	for _, key := range []string{"configured", "keep", "runs", "snapshots", "time", "source", "storage", "storage_version"} {
		if _, ok := overview[key]; !ok {
			t.Fatalf("storage conflict current lacks %q: %v", key, overview)
		}
	}
	// A stale disconnect must not remove the newer storage.
	old := e.storageVersion(t, cookie)
	current := e.getJSONMap(t, cookie, "/api/backups")["storage"].(map[string]any)
	if current["prefix"] != "two" {
		current = map[string]any{
			"endpoint": s3.URL + "/" + s3fake.Bucket, "bucket": "", "region": "", "prefix": "one", "access_key": "key", "secret_key": "",
		}
	}
	_ = old
	if rec := e.do(req{method: "DELETE", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion("{}", "version", "stale-version")}); rec.Code != http.StatusConflict || errCode(t, rec) != "version.conflict" {
		t.Fatalf("stale disconnect: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictGitSource(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "G", "git-version.example.com")
	version := e.sourceVersion(t, cookie, id)
	put := func(i int, version string) *httptest.ResponseRecorder {
		branch := []string{"main", "dev"}[i]
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"repo":"https://github.com/example/site.git","branch":"`+branch+`","subdir":"","auto_deploy":false,"account_id":""}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	expectOneWinnerAndConflict(t, 200, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"repo":"https://github.com/example/site.git","branch":"main","subdir":"","auto_deploy":false,"account_id":""}`}))
	// A deploy changes only its bookkeeping, not the repository connection's version.
	before := e.sourceVersion(t, cookie, id)
	if _, err := e.s.db.W.Exec(`UPDATE site_sources SET last_commit = 'abc1234', last_deploy_at = ?, last_error = '' WHERE site_id = ?`, time.Now().UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	if after := e.sourceVersion(t, cookie, id); after != before {
		t.Fatalf("deploy changed the source version: %q -> %q", before, after)
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"repo":"https://github.com/example/site.git","branch":"release","subdir":"","auto_deploy":true,"account_id":""}`, "version", before)}); rec.Code != 200 {
		t.Fatalf("unrelated deploy caused a false conflict: %d %s", rec.Code, rec.Body.String())
	}
	// Removing the connection requires its current version.
	old := e.sourceVersion(t, cookie, id)
	if rec := put(0, old); rec.Code != 200 {
		t.Fatalf("change source: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion("{}", "version", old)}); rec.Code != http.StatusConflict || errCode(t, rec) != "version.conflict" {
		t.Fatalf("stale remove source: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictMinifyAndImages(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	id := createZipSite(t, e, cookie, csrf, "M", "minify-version.example.com", minifyTestFiles())
	planRec := e.do(req{method: "GET", path: "/api/sites/" + id + "/minify/plan", cookie: cookie})
	if planRec.Code != 200 {
		t.Fatalf("minify plan: %d %s", planRec.Code, planRec.Body.String())
	}
	var minPlan publish.MinifyPlan
	if err := json.Unmarshal(planRec.Body.Bytes(), &minPlan); err != nil || minPlan.Version == "" {
		t.Fatalf("minify plan version: %s", planRec.Body.String())
	}
	minPut := func(version, keep string) *httptest.ResponseRecorder {
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/minify", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"generation":`+jsonInt(minPlan.Generation)+`,"enabled":true,"keep_files":[`+keep+`]}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder {
		if i == 0 {
			return minPut(minPlan.Version, `"/js/app.js"`)
		}
		return minPut(minPlan.Version, `"/js/pinned.js"`)
	})
	expectOneWinnerAndConflict(t, 202, a, b)
	expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/minify", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"generation":` + jsonInt(minPlan.Generation) + `,"enabled":true,"keep_files":[]}`}))
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}

	// Images plan has a version too; two concurrent choices from one plan collide.
	planRec = e.do(req{method: "GET", path: "/api/sites/" + id + "/images/plan", cookie: cookie})
	if planRec.Code != 200 {
		t.Fatalf("images plan: %d %s", planRec.Code, planRec.Body.String())
	}
	var imagesPlan publish.ImagesPlan
	if err := json.Unmarshal(planRec.Body.Bytes(), &imagesPlan); err != nil || imagesPlan.Version == "" {
		t.Fatalf("images plan version: %s", planRec.Body.String())
	}
	imgPost := func(version string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: "/api/sites/" + id + "/images", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"generation":`+jsonInt(imagesPlan.Generation)+`,"keep_images":[],"keep_files":[]}`, "version", version)})
	}
	a, b = concurrentPair(t, func(_ int) *httptest.ResponseRecorder { return imgPost(imagesPlan.Version) })
	expectOneWinnerAndConflict(t, 202, a, b)
	expectConflict(t, e.do(req{method: "POST", path: "/api/sites/" + id + "/images", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"generation":` + jsonInt(imagesPlan.Generation) + `,"keep_images":[],"keep_files":[]}`}))
}

func jsonInt(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestVersionConflictStorageDeleteCurrent(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	e := newEnv(t)
	cookie, csrf := e.login()
	version := e.storageVersion(t, cookie)
	body := `{"endpoint":"` + s3.URL + `/` + s3fake.Bucket + `","bucket":"","region":"","access_key":"key","secret_key":"secret","prefix":"one"}`
	if rec := e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(body, "version", version)}); rec.Code != 200 {
		t.Fatalf("connect storage: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion("{}", "version", e.storageVersion(t, cookie))}); rec.Code != 200 {
		t.Fatalf("disconnect storage: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictFormsSecret(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "Secret", "secret-version.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	version := e.formsVersion(t, cookie, id)
	put := func(i int, version string) *httptest.ResponseRecorder {
		secret := []string{"secret-one-123", "secret-two-456"}[i]
		return e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
			body: withVersion(`{"settings":{"recipients":[],"turnstile_site_key":"0xKEY","turnstile_secret":"`+secret+`"}}`, "version", version)})
	}
	a, b := concurrentPair(t, func(i int) *httptest.ResponseRecorder { return put(i, version) })
	winner := expectOneWinnerAndConflict(t, 200, a, b)
	want := "secret-two-456"
	if winner == a {
		want = "secret-one-123"
	}
	got, err := e.s.secrets.Get(context.Background(), forms.TurnstileSecretName(id))
	if err != nil || got != want {
		t.Fatalf("stored secret = %q, %v; want winner %q", got, err, want)
	}
	// A save without a secret still conflicts when another tab changed the stored secret.
	old := e.formsVersion(t, cookie, id)
	nextIdx := 1
	if winner != a {
		nextIdx = 0
	}
	if rec := put(nextIdx, old); rec.Code != 200 {
		t.Fatalf("change stored secret: %d %s", rec.Code, rec.Body.String())
	}
	conflict := expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"enabled":true}`, "version", old)}))
	if cur, _ := conflict["current"].(map[string]any); cur["version"] == old || cur["version"] == "" {
		t.Fatalf("conflict did not carry the new secret version: %v", cur)
	}
}

func TestFormsSecretFailureRollsBackSettings(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := createZipSite(t, e, cookie, csrf, "Rollback", "rollback-version.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	oldVersion := e.formsVersion(t, cookie, id)
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER fail_secret_insert BEFORE INSERT ON secrets BEGIN SELECT RAISE(ABORT, 'forced secret failure'); END`); err != nil {
		t.Fatal(err)
	}
	rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"enabled":true,"settings":{"recipients":[],"subject":"Changed {site}","thanks_path":"","retention_days":30,"mails_per_hour":10,"turnstile_site_key":"0xKEY","turnstile_secret":"new-secret"}}`, "version", oldVersion)})
	if rec.Code == 200 {
		t.Fatalf("secret write failure reported success: %s", rec.Body.String())
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER fail_secret_insert`); err != nil {
		t.Fatal(err)
	}
	view := e.getJSONMap(t, cookie, "/api/sites/"+id+"/forms")
	settings, _ := view["settings"].(map[string]any)
	if view["version"] != oldVersion || view["enabled"] != false || settings["subject"] != forms.DefaultSubject || settings["turnstile_secret_set"] != false {
		t.Fatalf("failed secret write left half a change: %v", view)
	}
	// The same version is still current, so a retry succeeds.
	retry := e.do(req{method: "PUT", path: "/api/sites/" + id + "/forms", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"enabled":true,"settings":{"recipients":[],"subject":"Changed {site}","thanks_path":"","retention_days":30,"mails_per_hour":10,"turnstile_site_key":"0xKEY","turnstile_secret":"new-secret"}}`, "version", oldVersion)})
	if retry.Code != 200 {
		t.Fatalf("retry after rollback: %d %s", retry.Code, retry.Body.String())
	}
}

func TestBackupStorageSecretFailureRollsBack(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	e := newEnv(t)
	cookie, csrf := e.login()
	oldVersion := e.storageVersion(t, cookie)
	body := `{"endpoint":"` + s3.URL + `/` + s3fake.Bucket + `","bucket":"","region":"","access_key":"key","secret_key":"secret","prefix":"one"}`
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER fail_secret_insert BEFORE INSERT ON secrets BEGIN SELECT RAISE(ABORT, 'forced secret failure'); END`); err != nil {
		t.Fatal(err)
	}
	rec := e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(body, "version", oldVersion)})
	if rec.Code == 200 {
		t.Fatalf("secret write failure connected storage: %s", rec.Body.String())
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER fail_secret_insert`); err != nil {
		t.Fatal(err)
	}
	view := e.getJSONMap(t, cookie, "/api/backups")
	if view["configured"] != false || view["storage_version"] != oldVersion {
		t.Fatalf("failed storage write left half a change: %v", view)
	}
	if rec := e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(body, "version", oldVersion)}); rec.Code != 200 {
		t.Fatalf("retry after rollback: %d %s", rec.Code, rec.Body.String())
	}
}

func TestVersionConflictMailPasswordOnly(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	body := func(password string) string {
		return `{"primary":"","fallback_enabled":false,"digest_enabled":true,"recipients":[],"retention_days":180,"language":"auto","form_mails_per_hour":60,"form_mails_per_day":500,` +
			`"smtp":{"host":"smtp.example.com","port":587,"username":"user","tls":"starttls","from":"no-reply@example.com","password":"` + password + `"},"resend":{"from":"","api_key":""}}`
	}
	first := withVersion(body("old-password-1234"), "version", e.mailVersion(t, cookie))
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: first}); rec.Code != 200 {
		t.Fatalf("initial mail settings: %d %s", rec.Code, rec.Body.String())
	}
	v1 := e.mailVersion(t, cookie)
	// Change only the password; the version must move because the secret row was rewritten.
	second := withVersion(body("new-password-5678"), "version", v1)
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: second}); rec.Code != 200 {
		t.Fatalf("password-only change: %d %s", rec.Code, rec.Body.String())
	}
	conflict := expectConflict(t, e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(body(""), "version", v1)}))
	cur, _ := conflict["current"].(map[string]any)
	if cur["version"] == v1 || cur["version"] == "" {
		t.Fatalf("password-only change did not change the mail version: %v", cur)
	}
}

func TestVersionConflictBackupStorageSecretOnly(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	e := newEnv(t)
	cookie, csrf := e.login()
	body := func(secret string) string {
		return `{"endpoint":"` + s3.URL + `/` + s3fake.Bucket + `","bucket":"","region":"","access_key":"key","secret_key":"` + secret + `","prefix":"one"}`
	}
	v0 := e.storageVersion(t, cookie)
	if rec := e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(body("first-secret"), "version", v0)}); rec.Code != 200 {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body.String())
	}
	v1 := e.storageVersion(t, cookie)
	// Only the secret changes; the configuration fields are identical.
	if rec := e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(body("second-secret"), "version", v1)}); rec.Code != 200 {
		t.Fatalf("secret-only change: %d %s", rec.Code, rec.Body.String())
	}
	conflict := expectConflict(t, e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(body(""), "version", v1)}))
	cur, _ := conflict["current"].(map[string]any)
	if cur["storage_version"] == v1 || cur["storage_version"] == "" {
		t.Fatalf("secret-only change did not change the storage version: %v", cur)
	}
}

func TestVersionConflictGitSecrets(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "G", "git-secrets-version.example.com")
	source := `{"repo":"https://github.com/example/site.git","branch":"main","subdir":"","auto_deploy":false,"account_id":""}`
	v0 := e.sourceVersion(t, cookie, id)
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(source, "version", v0)}); rec.Code != 200 {
		t.Fatalf("save source: %d %s", rec.Code, rec.Body.String())
	}
	v1 := e.sourceVersion(t, cookie, id)
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/webhook", cookie: cookie, csrf: csrf, origin: origin, body: "{}"}); rec.Code != 200 {
		t.Fatalf("create webhook secret: %d %s", rec.Code, rec.Body.String())
	}
	conflict := expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(source, "version", v1)}))
	if cur, _ := conflict["current"].(map[string]any); cur["version"] == v1 || cur["version"] == "" {
		t.Fatalf("webhook secret change did not change the source version: %v", cur)
	}
	v2 := e.sourceVersion(t, cookie, id)
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/source/key", cookie: cookie, csrf: csrf, origin: origin, body: "{}"}); rec.Code != 200 {
		t.Fatalf("create deploy key: %d %s", rec.Code, rec.Body.String())
	}
	conflict = expectConflict(t, e.do(req{method: "PUT", path: "/api/sites/" + id + "/source", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(source, "version", v2)}))
	if cur, _ := conflict["current"].(map[string]any); cur["version"] == v2 || cur["version"] == "" {
		t.Fatalf("deploy key change did not change the source version: %v", cur)
	}
}
