package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/gitsrc"
	"github.com/badursun/zerostack-hosting-panel/internal/loadtest"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
)

// intentionalNulls documents every JSON null path the panel GET answers may contain. Field
// names are preceded by a dot, arrays by "[]" (without an index), e.g. ".domains[].proxied".
var intentionalNulls = map[string]string{
	".domains[].proxied": "proxy state is unknown until Cloudflare answers",
	".models[].price":    "the vendor publishes no price for this model and the user set none",
	".analysis":          "no analysis has run for this site yet",
	".optimization":      "Optimize has not run for this site yet",
	".loadtest":          "no load test has run for this site yet",
	".images":            "no images were converted for this site yet",
	".minify":            "minification has not run for this site yet",
}

// assertNoUnexpectedNulls walks a successful JSON answer and fails on every null that is not
// in intentionalNulls. A missing list (a Go nil slice encoded as null) once left the panel blank.
func assertNoUnexpectedNulls(t *testing.T, when, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	var v any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("%s %s: invalid JSON (%d): %v: %s", when, what, rec.Code, err, rec.Body.String())
	}
	if rec.Code >= 400 {
		t.Fatalf("%s %s: %d %s", when, what, rec.Code, rec.Body.String())
	}
	var walk func(path string, v any)
	walk = func(path string, v any) {
		switch v := v.(type) {
		case nil:
			if reason, ok := intentionalNulls[path]; ok {
				_ = reason
				return
			}
			t.Errorf("%s %s: %s is null", when, what, path)
		case map[string]any:
			for k, x := range v {
				walk(path+"."+k, x)
			}
		case []any:
			for _, x := range v {
				walk(path+"[]", x)
			}
		}
	}
	walk("", v)
}

func TestPanelGETAnswersHaveNoMissingLists(t *testing.T) {
	// A bare installation has no storage, no public IPs and no accounts yet.
	bare := newEnv(t)
	bareCookie, _ := bare.login()
	for _, path := range []string{
		"/api/system",
		"/api/backups",
		"/api/backups/runs",
		"/api/audit/archives",
		"/api/cloudflare/accounts",
		"/api/cloudflare/zones",
		"/api/sites",
		"/api/git/accounts",
		"/api/mcp/tokens",
		"/api/mcp/confirmations",
		"/api/mail/settings",
		"/api/mail/log",
		"/api/update",
		"/api/forms/summary",
		"/api/agent/providers",
		"/api/agent/sessions",
	} {
		rec := bare.do(req{method: "GET", path: path, cookie: bareCookie})
		assertNoUnexpectedNulls(t, "bare install", path, rec)
	}

	store := s3fake.New(t, time.Now)
	e := newEnvWith(t, func(c *config.Config) {
		c.PublicIPs = "192.0.2.10"
		c.PreviewHost = "p.example.com"
		c.PreviewURL = "https://p.example.com"
		c.S3Endpoint, c.S3Region, c.S3Bucket, c.S3Prefix = store.URL, "auto", s3fake.Bucket, "zs"
		c.S3AccessKey, c.S3SecretKey, c.BackupTime = "key", config.NewSecret("secret"), "03:00"
	})
	fake := newFakeCloudflare(t)
	fake.add("tok-valid", &fakeCFAccount{
		zones:    []cloudflare.Zone{{ID: "z1", Name: "example.com"}},
		sslModes: map[string]string{"z1": "full"},
	})
	e.s.cf = cloudflare.NewClient(fake.srv.URL, fake.srv.Client())
	cookie, csrf := e.login()
	ctx := context.Background()

	check := func(when, path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := e.do(req{method: "GET", path: path, cookie: cookie})
		assertNoUnexpectedNulls(t, when, path, rec)
		return rec
	}

	// Empty state: lists answer [] instead of null even before anything exists.
	for _, path := range []string{
		"/api/health",
		"/api/health/sites",
		"/api/session",
		"/api/account/sessions",
		"/api/account/2fa",
		"/api/audit?q=no-such-entry-for-this-test",
		"/api/audit/settings",
		"/api/audit/retention/impact?days=30",
		"/api/audit/archives",
		"/api/sites",
		"/api/settings",
		"/api/system",
		"/api/git/accounts",
		"/api/mcp/tokens",
		"/api/mcp/confirmations",
		"/api/mail/settings",
		"/api/mail/log",
		"/api/backups",
		"/api/backups/runs",
		"/api/cloudflare/accounts",
		"/api/cloudflare/zones",
		"/api/update",
		"/api/forms/summary",
		"/api/key-backup",
	} {
		check("empty", path)
	}

	// Seed one of everything the panel lists: a site with files and redirects, reminders and
	// a mail log entry, a Git account, a backup, a connected Cloudflare account, and all three
	// performance jobs.
	const siteDomain = "lists.example.com"
	html := `<!doctype html><html><body><p>` + strings.Repeat("lists ", 300) + `</p><img src="/missing.png"></body></html>`
	siteID := createZipSite(t, e, cookie, csrf, "Lists", siteDomain, map[string]string{
		"index.html":    html,
		"assets/app.js": strings.Repeat("console.log('lists');\n", 400),
	})
	// A second site has no redirects: its backup must still store an empty list, not null.
	createZipSite(t, e, cookie, csrf, "Plain", "plain.example.com", map[string]string{"index.html": "<h1>plain</h1>"})
	// Empty per-site collections.
	check("empty", "/api/sites/"+siteID+"/redirects")
	check("empty", "/api/sites/"+siteID+"/notifications")
	check("empty", "/api/sites/"+siteID+"/performance")
	check("empty", "/api/sites/"+siteID+"/cloudflare")
	check("empty", "/api/sites/"+siteID+"/cloudflare/protection")
	check("empty", "/api/sites/"+siteID+"/images/progress")
	check("empty", "/api/sites/"+siteID+"/images/plan")
	check("empty", "/api/sites/"+siteID+"/minify/progress")
	check("empty", "/api/sites/"+siteID+"/minify/plan")
	check("empty", "/api/sites/"+siteID+"/forms")
	check("empty", "/api/sites/"+siteID+"/forms/messages")
	check("empty", "/api/sites/"+siteID+"/forms/turnstile")
	testMsg, err := e.s.forms.CreateTestMessage(ctx, siteID)
	if err != nil {
		t.Fatalf("create test form message: %v", err)
	}
	check("with a form message", "/api/sites/"+siteID+"/forms")
	check("with a form message", "/api/sites/"+siteID+"/forms/messages")
	check("with a form message", "/api/sites/"+siteID+"/forms/messages/"+strconv.FormatInt(testMsg.ID, 10))
	check("with a form message", "/api/sites/"+siteID+"/forms/turnstile")
	check("with a form message", "/api/forms/summary")
	check("empty", "/api/sites/"+siteID+"/forms/connect")
	check("empty", "/api/dashboard")
	if rec := e.do(req{method: "PUT", path: "/api/sites/" + siteID + "/redirects", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(`{"redirects":[{"from":"/old","to":"/","code":301}]}`, "version", e.redirectsVersion(t, cookie, siteID))}); rec.Code != 200 {
		t.Fatalf("redirects: %d %s", rec.Code, rec.Body.String())
	}

	port, _ := startPlainSMTP(t)
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin,
		body: withVersion(mailSettingsBody(port, ""), "version", e.mailVersion(t, cookie))}); rec.Code != 200 {
		t.Fatalf("mail settings: %d %s", rec.Code, rec.Body.String())
	}
	expires := time.Now().UTC().AddDate(0, 0, 5).Format("2006-01-02")
	if _, err := e.s.db.W.Exec(`UPDATE sites SET expires_on = ? WHERE id = ?`, expires, siteID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.mailer.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	// A planned reminder has a message but no attempts yet.
	check("after planning reminders", "/api/sites/"+siteID+"/notifications")
	var msgID int64
	if err := e.s.db.R.QueryRow(`SELECT id FROM mail_messages`).Scan(&msgID); err != nil {
		t.Fatal(err)
	}
	if err := e.s.mailer.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}

	gitAPI := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer gitAPI.Close()
	defer gitsrc.UseTestTLS(gitAPI.Client().Transport.(*http.Transport).TLSClientConfig)()
	gitHost := strings.TrimPrefix(gitAPI.URL, "https://")
	if _, err := e.s.db.W.Exec(`INSERT INTO git_accounts (id, provider, host, login, created_at) VALUES ('g_lists','github',?,'admin',?)`,
		gitHost, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := e.s.secrets.Set(ctx, accountSecret("g_lists"), "tok-lists"); err != nil {
		t.Fatal(err)
	}
	if rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts", `{"token":"tok-valid"}`); rec.Code != 201 {
		t.Fatalf("connect cloudflare: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/sites/" + siteID + "/analyze", "/api/sites/" + siteID + "/optimize"} {
		if rec := cfPost(e, cookie, csrf, path, "{}"); rec.Code != http.StatusAccepted {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
	}
	if rec := cfPost(e, cookie, csrf, "/api/backups/run", "{}"); rec.Code != http.StatusAccepted {
		t.Fatalf("backup run: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatalf("jobs: %v", err)
	}

	// A finished load test row, so the performance answer includes its result and stats lists.
	now := time.Now().UnixMilli()
	lr := loadtest.Result{
		Requests: 10, Concurrency: 1, MaxSeconds: 30, DurationMS: 5, CacheDropped: true, PathCount: 1,
		Overall:     loadtest.Stats{Count: 10, Encodings: map[string]int{"br": 10}},
		Cold:        loadtest.Stats{Count: 1, Encodings: map[string]int{"br": 1}},
		Warm:        loadtest.Stats{Count: 6, Encodings: map[string]int{"br": 6}},
		Conditional: loadtest.Stats{Count: 3, Encodings: map[string]int{"br": 3}},
		Origin:      loadtest.OriginStats{Available: true},
		Note:        loadtest.Note,
	}
	rawResult, _ := json.Marshal(lr)
	if _, err := e.s.db.W.Exec(`INSERT INTO site_loadtests (site_id, state, preset, requests, concurrency, max_seconds, queued_at, started_at, finished_at, result, error)
		VALUES (?, 'done', 'light', 10, 1, 30, ?, ?, ?, ?, '') ON CONFLICT(site_id) DO UPDATE SET state = 'done', result = excluded.result`,
		siteID, now, now, now, string(rawResult)); err != nil {
		t.Fatal(err)
	}

	paths := []string{
		"/api/sites",
		"/api/sites/" + siteID,
		"/api/sites/" + siteID + "/redirects",
		"/api/sites/" + siteID + "/files",
		"/api/sites/" + siteID + "/files/text?path=/index.html",
		"/api/sites/" + siteID + "/releases",
		"/api/sites/" + siteID + "/holding",
		"/api/sites/" + siteID + "/thumbnail",
		"/api/sites/" + siteID + "/source",
		"/api/sites/" + siteID + "/notifications",
		"/api/sites/" + siteID + "/cloudflare",
		"/api/sites/" + siteID + "/cloudflare/protection",
		"/api/sites/" + siteID + "/cloudflare/dns/preview?domain=" + siteDomain,
		"/api/sites/" + siteID + "/performance",
		"/api/cloudflare/accounts",
		"/api/cloudflare/zones",
		"/api/cloudflare/dns/preview?domain=fresh.example.com",
		"/api/domains/twin?domain=example.com",
		"/api/git/accounts",
		"/api/mcp/tokens",
		"/api/mcp/confirmations",
		"/api/git/accounts/g_lists/repos",
		"/api/git/accounts/g_lists/branches?repo=owner/repo",
		"/api/mail/settings",
		"/api/mail/log",
		"/api/mail/log?q=no-such-recipient",
		"/api/backups",
		"/api/backups/runs",
		"/api/audit",
		"/api/audit/settings",
		"/api/audit/retention/impact?days=30",
		"/api/audit/archives",
		"/api/account/sessions",
		"/api/settings",
		"/api/system",
	}
	entry, progress := e.s.progress.start("lists-progress")
	progress(1, 2)
	check("with progress", "/api/progress/lists-progress")
	e.s.progress.finish("lists-progress", entry)
	for _, path := range paths {
		check("with data", path)
	}
	var backups struct {
		Snapshots []string `json:"snapshots"`
	}
	rec := check("with data", "/api/backups")
	if err := json.Unmarshal(rec.Body.Bytes(), &backups); err != nil || len(backups.Snapshots) == 0 {
		t.Fatalf("backup snapshot missing: %s", rec.Body.String())
	}
	check("with data", "/api/backups/"+backups.Snapshots[0])

	// An archived month makes the archive list non-empty as well.
	recordAudit(t, e, time.Date(2020, 1, 15, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatal(err)
	}
	check("with an archive", "/api/audit/archives")

	// An agent session with one turn (no provider configured: it ends at once).
	siteForAgent := e.createSite(cookie, csrf, "Agent nulls", "agent-nulls.example.com")
	rec = e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin, body: `{"site_id":"` + siteForAgent + `"}`})
	agentID, _ := decodeBody(t, rec)["id"].(string)
	e.do(req{method: "POST", path: "/api/agent/sessions/" + agentID + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"hello"}`})
	check("with an agent session", "/api/agent/sessions")
	check("with an agent session", "/api/agent/sessions/"+agentID)
	check("with an agent draft", "/api/agent/sessions/"+agentID+"/draft")
	check("with an agent draft", "/api/agent/sessions/"+agentID+"/draft/file?path=/index.html")

	// Every GET route the panel can call is exercised above, except binary downloads.
	covered := map[string]bool{
		"/api/health": true, "/api/session": true, "/api/account/sessions": true, "/api/account/2fa": true, "/api/audit": true,
		"/api/sites": true, "/api/sites/{id}": true, "/api/sites/{id}/redirects": true, "/api/sites/{id}/files": true,
		"/api/sites/{id}/files/text": true, "/api/sites/{id}/releases": true, "/api/sites/{id}/thumbnail": true,
		"/api/settings": true, "/api/system": true, "/api/sites/{id}/source": true,
		"/api/git/accounts": true, "/api/git/accounts/{account}/repos": true, "/api/git/accounts/{account}/branches": true,
		"/api/mail/settings": true, "/api/mail/log": true, "/api/sites/{id}/notifications": true,
		"/api/backups": true, "/api/backups/runs": true, "/api/backups/{snapshot}": true,
		"/api/audit/settings": true, "/api/audit/retention/impact": true, "/api/audit/archives": true,
		"/api/cloudflare/accounts": true, "/api/cloudflare/zones": true, "/api/cloudflare/dns/preview": true, "/api/domains/twin": true,
		"/api/sites/{id}/cloudflare": true, "/api/sites/{id}/cloudflare/protection": true, "/api/sites/{id}/cloudflare/dns/preview": true,
		"/api/sites/{id}/performance": true, "/api/sites/{id}/images/progress": true, "/api/sites/{id}/images/plan": true,
		"/api/sites/{id}/minify/progress": true, "/api/sites/{id}/minify/plan": true, "/api/sites/{id}/forms/connect": true,
		"/api/update": true, "/api/onboarding/checks": true, "/api/health/sites": true, "/api/progress/{id}": true,
		"/api/sites/{id}/forms": true, "/api/sites/{id}/forms/messages": true,
		"/api/sites/{id}/forms/messages/{mid}": true, "/api/forms/summary": true,
		"/api/sites/{id}/forms/turnstile": true, "/api/dashboard": true,
		"/api/sites/{id}/holding": true, "/api/key-backup": true, "/api/mcp/tokens": true, "/api/mcp/confirmations": true,
		// The agent provider answers are checked with a fake vendor in agent_providers_test.go.
		"/api/agent/providers": true, "/api/agent/providers/{id}/models": true, "/api/agent/providers/{id}/quota": true,
		"/api/agent/sessions": true, "/api/agent/sessions/{id}": true,
		"/api/agent/sessions/{id}/draft": true, "/api/agent/sessions/{id}/draft/file": true,
	}
	binary := map[string]string{
		"/api/sites/{id}/files/raw":       "binary file download",
		"/api/audit/archives/{name}":      "binary archive download",
		"/api/holding/preview":            "HTML holding page preview",
		"/api/agent/sessions/{id}/stream": "SSE event stream",
	}
	for _, rt := range e.s.routes {
		if rt.method != http.MethodGet {
			continue
		}
		if covered[rt.path] {
			continue
		}
		if _, ok := binary[rt.path]; ok {
			continue
		}
		t.Errorf("GET route not scanned: %s", rt.path)
	}
}
