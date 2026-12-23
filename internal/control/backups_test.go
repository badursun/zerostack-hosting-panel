package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
)

func TestBackupAPI(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	const secret = "s3-canary-secret"
	e := newEnvWith(t, func(c *config.Config) {
		c.S3Endpoint, c.S3Region, c.S3Bucket, c.S3Prefix = s3.URL, "auto", s3fake.Bucket, "zs"
		c.S3AccessKey, c.S3SecretKey, c.BackupTime = "key", config.NewSecret(secret), "03:00"
	})
	cookie, csrf := e.login()
	do := func(method, path, body string) *httptest.ResponseRecorder {
		return e.do(req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body})
	}
	id := e.createSite(cookie, csrf, "B", "b.example.com")
	if rec := do("POST", "/api/backups/run", "{}"); rec.Code != http.StatusAccepted {
		t.Fatalf("run: %s", rec.Body.String())
	}
	if rec := do("POST", "/api/backups/run", "{}"); errCode(t, rec) != "backup.busy" {
		t.Fatalf("second run: %s", rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var list struct {
		Configured bool
		Snapshots  []string
		Runs       []backupRun
	}
	rec := do("GET", "/api/backups", "")
	json.Unmarshal(rec.Body.Bytes(), &list)
	if !list.Configured || len(list.Snapshots) != 1 || len(list.Runs) != 1 || list.Runs[0].State != "done" || list.Runs[0].Trigger != "manual" {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), secret) || strings.Contains(e.logs.String(), secret) {
		t.Fatal("storage secret leaked")
	}
	snap := "/api/backups/" + list.Snapshots[0]
	if rec := do("GET", snap, ""); !strings.Contains(rec.Body.String(), `"same_content":true`) || !strings.Contains(rec.Body.String(), `"exists":true`) || !strings.Contains(rec.Body.String(), `"redirects_differ":false`) {
		t.Fatalf("snapshot: %s", rec.Body.String())
	}
	if rec := do("GET", "/api/backups/20200101T000000Z", ""); rec.Code != 404 {
		t.Fatalf("unknown snapshot: %d", rec.Code)
	}

	do("PUT", "/api/sites/"+id+"/redirects", withVersion(`{"redirects":[{"from":"/old","to":"/","code":301}]}`, "version", e.redirectsVersion(t, cookie, id)))
	if rec := do("GET", snap, ""); !strings.Contains(rec.Body.String(), `"redirects_differ":true`) {
		t.Fatalf("redirects: %s", rec.Body.String())
	}

	// Delete the site, take its domain with another one, and try to bring it back.
	do("POST", "/api/sites/"+id+"/state", `{"state":"suspended"}`)
	do("DELETE", "/api/sites/"+id, `{"confirm":"B"}`)
	e.createSite(cookie, csrf, "Other", "b.example.com")
	if rec := do("GET", snap, ""); !strings.Contains(rec.Body.String(), `"conflicts":["b.example.com"]`) {
		t.Fatalf("conflict not shown: %s", rec.Body.String())
	}
	body := `{"sites":["` + id + `"],"metadata":true,"confirm":"restore"}`
	if rec := do("POST", snap+"/restore", strings.Replace(body, `"restore"`, `""`, 1)); errCode(t, rec) != "restore.confirmation" {
		t.Fatalf("unconfirmed: %s", rec.Body.String())
	}
	if rec := do("POST", snap+"/restore", body); !strings.Contains(rec.Body.String(), `"error":"domain.taken"`) {
		t.Fatalf("restore over another site: %s", rec.Body.String())
	}
	rec = do("GET", "/api/sites", "")
	var sites struct{ Sites []struct{ ID string } }
	json.Unmarshal(rec.Body.Bytes(), &sites)
	other := sites.Sites[0].ID
	do("PATCH", "/api/sites/"+other, withVersion(`{"domains":[{"name":"o.example.com","primary":true,"redirect":false}]}`, "details_version", e.siteDetailsVersion(t, cookie, other)))
	if rec := do("POST", snap+"/restore", body); !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("restore: %s", rec.Body.String())
	}
	if rec := do("GET", "/api/sites/"+id, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "b.example.com") {
		t.Fatalf("restored site: %s", rec.Body.String())
	}

	// Storage down: the page still answers.
	s3.Fail = func(string, string) int { return http.StatusForbidden }
	if rec := do("GET", "/api/backups", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"storage_error":"backup.storage_denied"`) {
		t.Fatalf("storage down: %s", rec.Body.String())
	}
}

func TestConnectStorageInPanel(t *testing.T) {
	t.Parallel()
	s3 := s3fake.New(t, time.Now)
	e := newEnv(t)
	cookie, csrf := e.login()
	const secret = "panel-canary-secret"
	put := func(body string) *httptest.ResponseRecorder {
		return e.do(req{method: "PUT", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin, body: withVersion(body, "version", e.storageVersion(t, cookie))})
	}
	get := func() string { return e.do(req{method: "GET", path: "/api/backups", cookie: cookie}).Body.String() }
	// R2 shows the address with the bucket at the end; both forms work.
	good := `{"endpoint":"` + s3.URL + `/` + s3fake.Bucket + `","bucket":"","region":"","prefix":"","access_key":"key","secret_key":"` + secret + `"}`

	s3.Fail = func(method, _ string) int {
		if method == http.MethodPut {
			return http.StatusForbidden // a read-only key is found out now, not at 3 a.m.
		}
		return 0
	}
	if rec := put(good); errCode(t, rec) != "backup.storage_denied" || !strings.Contains(get(), `"configured":false`) {
		t.Fatalf("read-only key: %s", rec.Body.String())
	}
	s3.Fail = nil
	for body, code := range map[string]string{
		strings.Replace(good, s3.URL+"/"+s3fake.Bucket, "ftp://x", 1):     "backup.storage_invalid",
		strings.Replace(good, s3.URL, "http://s3.example.com", 1):         "backup.storage_invalid", // never without TLS over the internet
		strings.Replace(good, `"prefix":""`, `"prefix":"../x"`, 1):        "backup.storage_invalid",
		strings.Replace(good, `"access_key":"key"`, `"access_key":""`, 1): "backup.storage_invalid",
	} {
		if rec := put(body); errCode(t, rec) != code {
			t.Errorf("%s: %s", body, rec.Body.String())
		}
	}
	if rec := put(good); rec.Code != 200 {
		t.Fatalf("connect: %s", rec.Body.String())
	}
	if len(s3.Objects) != 0 {
		t.Fatalf("test object left behind: %v", s3.Keys(""))
	}
	body := get()
	if !strings.Contains(body, `"bucket":"bkt"`) || !strings.Contains(body, `"source":"panel"`) || strings.Contains(body, secret) || strings.Contains(e.logs.String(), secret) {
		t.Fatalf("storage view: %s", body)
	}
	// Without a new secret the stored one stays, but only for the same storage and key.
	if rec := put(strings.Replace(strings.Replace(good, secret, "", 1), `"prefix":""`, `"prefix":"other"`, 1)); rec.Code != 200 {
		t.Fatalf("change the folder: %s", rec.Body.String())
	}
	if rec := put(`{"endpoint":"https://elsewhere.example","bucket":"bkt","region":"","prefix":"","access_key":"key","secret_key":""}`); errCode(t, rec) != "backup.storage_invalid" {
		t.Fatalf("stored secret offered to another host: %s", rec.Body.String())
	}
	// It survives a restart.
	e.s.backups.Store(nil)
	if err := e.s.loadBackupStorage(context.Background()); err != nil || e.s.backups.Load() == nil || e.s.backups.Load().Prefix != "other" {
		t.Fatalf("after restart: %v", err)
	}
	e.do(req{method: "DELETE", path: "/api/backups/storage", cookie: cookie, csrf: csrf, origin: origin, body: withVersion("{}", "version", e.storageVersion(t, cookie))})
	if !strings.Contains(get(), `"configured":false`) {
		t.Fatal("still connected")
	}
}

func TestBackupsNotConfigured(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	if rec := e.do(req{method: "GET", path: "/api/backups", cookie: cookie}); !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/backups/run", cookie: cookie, csrf: csrf, origin: origin, body: "{}"}); errCode(t, rec) != "backup.not_configured" {
		t.Fatalf("run: %s", rec.Body.String())
	}
}

func TestBackupRunHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	e.s.now = func() time.Time { return now }
	cookie, _ := e.login()
	for i := range 5 {
		state, at := "done", now.Add(time.Duration(i)*time.Minute)
		switch i {
		case 0:
			at = now.Add(-2 * backupRunAge)
		case 3:
			state = "failed"
		}
		if _, err := e.s.db.W.Exec(`INSERT INTO backup_runs (trigger, state, started_at) VALUES ('schedule', ?, ?)`, state, at.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	get := func(query string) (n int, next string) {
		rec := e.do(req{method: "GET", path: "/api/backups/runs" + query, cookie: cookie})
		var p struct {
			Runs       []backupRun
			NextCursor string `json:"next_cursor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
		return len(p.Runs), p.NextCursor
	}
	n, next := get("?limit=3")
	if n != 3 || next == "" {
		t.Fatalf("first page: %d %q", n, next)
	}
	if n, next = get("?limit=3&cursor=" + next); n != 2 || next != "" {
		t.Fatalf("second page: %d %q", n, next)
	}
	if n, _ = get("?state=failed"); n != 1 {
		t.Fatalf("failed: %d", n)
	}
	if rec := e.do(req{method: "GET", path: "/api/backups/runs?state=x", cookie: cookie}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad state: %d", rec.Code)
	}
	if err := e.s.pruneBackupRuns(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, _ = get(""); n != 4 {
		t.Fatalf("after pruning: %d", n)
	}
}
