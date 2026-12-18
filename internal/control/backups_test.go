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
	if rec := do("GET", snap, ""); !strings.Contains(rec.Body.String(), `"same_content":true`) || !strings.Contains(rec.Body.String(), `"exists":true`) {
		t.Fatalf("snapshot: %s", rec.Body.String())
	}
	if rec := do("GET", "/api/backups/20200101T000000Z", ""); rec.Code != 404 {
		t.Fatalf("unknown snapshot: %d", rec.Code)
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
	do("PATCH", "/api/sites/"+other, `{"domains":[{"name":"o.example.com","primary":true,"redirect":false}]}`)
	if rec := do("POST", snap+"/restore", body); !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("restore: %s", rec.Body.String())
	}
	if rec := do("GET", "/api/sites/"+id, ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), "b.example.com") {
		t.Fatalf("restored site: %s", rec.Body.String())
	}

	// Storage down: the page still answers.
	s3.Fail = func(string, string) int { return http.StatusForbidden }
	if rec := do("GET", "/api/backups", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"storage_error":"backup.storage"`) {
		t.Fatalf("storage down: %s", rec.Body.String())
	}
}

func TestBackupsNotConfigured(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	if rec := e.do(req{method: "GET", path: "/api/backups", cookie: cookie}); !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("list: %s", rec.Body.String())
	}
	if rec := e.do(req{method: "POST", path: "/api/backups/run", cookie: cookie, csrf: csrf, origin: origin, body: "{}"}); errCode(t, rec) != "backup.not_configured" {
		t.Fatalf("run: %s", rec.Body.String())
	}
}
