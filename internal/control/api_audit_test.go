package control

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/backup"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
)

func recordAudit(t *testing.T, e *env, at time.Time, actor, ip, action, target, result string, details map[string]any) int64 {
	t.Helper()
	if err := e.s.audit.Record(context.Background(), audit.Entry{At: at, Actor: actor, IP: ip, Action: action,
		Target: target, Result: result, Details: details}); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := e.s.db.R.QueryRow(`SELECT max(id) FROM audit_log`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func auditGet(t *testing.T, e *env, cookie *http.Cookie, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := e.do(req{method: "GET", path: path, cookie: cookie})
	var m map[string]any
	if rec.Code == 200 {
		if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
			t.Fatalf("%s: invalid JSON: %s", path, rec.Body.String())
		}
	}
	return rec, m
}

func TestAuditListFiltersAndCursor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, _ := e.login() // adds one auth.login entry at "now"
	t1 := time.Date(2025, 1, 15, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 2, 20, 10, 0, 0, 0, time.UTC)
	ids := []int64{
		recordAudit(t, e, t1, "admin", "203.0.113.5", "auth.login", "", audit.OK, nil),
		recordAudit(t, e, t1.Add(time.Minute), "admin", "203.0.113.5", "site.create", "s_1", audit.OK, map[string]any{"path": "/index.html"}),
		recordAudit(t, e, t2, "webhook", "198.51.100.7", "site.create", "s_2", audit.Failed, nil),
		recordAudit(t, e, t2.Add(time.Minute), "admin", "198.51.100.7", "site.delete", "s_1", audit.OK, nil),
		recordAudit(t, e, t2.Add(2*time.Minute), "admin", "203.0.113.5", "file.write", "s_1", audit.Denied, nil),
		recordAudit(t, e, t2.Add(3*time.Minute), "anonymous", "203.0.113.9", "auth.login", "", audit.Failed, nil),
	}

	// Cursor pagination walks every row exactly once, newest first.
	var seen []int64
	cursor := ""
	for pages := 0; pages < 20; pages++ {
		path := "/api/audit?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		rec, m := auditGet(t, e, cookie, path)
		if rec.Code != 200 {
			t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
		}
		entries, _ := m["entries"].([]any)
		for _, raw := range entries {
			entry := raw.(map[string]any)
			seen = append(seen, int64(entry["id"].(float64)))
		}
		if len(entries) > 0 {
			if _, ok := entries[0].(map[string]any)["details"]; !ok {
				t.Fatal("details missing")
			}
		}
		next, _ := m["next_cursor"].(string)
		if next == "" {
			break
		}
		// The legacy `before` alias works too.
		if pages == 0 {
			if rec2, _ := auditGet(t, e, cookie, "/api/audit?limit=2&before="+next); rec2.Code != 200 {
				t.Fatalf("before alias: %d", rec2.Code)
			}
		}
		cursor = next
	}
	var total int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log`).Scan(&total)
	if len(seen) != total || len(seen) < len(ids)+1 {
		t.Fatalf("paged %d of %d rows", len(seen), total)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] >= seen[i-1] {
			t.Fatalf("not newest-first: %v", seen)
		}
	}

	check := func(name, query string, want int) {
		t.Helper()
		rec, m := auditGet(t, e, cookie, "/api/audit?limit=100&"+query)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
		entries, _ := m["entries"].([]any)
		if len(entries) != want {
			t.Fatalf("%s: got %d entries, want %d: %s", name, len(entries), want, rec.Body.String())
		}
	}
	check("exact action", "action=site.create", 2)
	check("group", "action=site", 3)
	check("legacy group", "action=site.", 3)
	check("result failed", "result=failed", 2)
	check("site", "site=s_1", 3)
	check("date days", "from=2025-02-01&to=2025-02-20", 4)
	check("date exact rfc3339", "from=2025-02-20T10:00:00Z&to=2025-02-20T10:02:00Z", 2)
	check("q actor", "q=WEBHOOK", 1)
	check("q ip", "q=198.51", 2)
	check("q none", "q=nobody-here", 0)
	check("combined", "action=site&site=s_2&result=failed", 1)
	for _, query := range []string{"cursor=x", "limit=-1", "from=nope", "to=2025-02-01&from=2025-02-02", "result=nope", "q=" + strings.Repeat("x", 201)} {
		rec := e.do(req{method: "GET", path: "/api/audit?" + query, cookie: cookie})
		if rec.Code != 422 || errCode(t, rec) != "audit.invalid_filter" {
			t.Errorf("%s: %d %s", query, rec.Code, rec.Body.String())
		}
	}
}

func TestAuditListLimitCap(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, _ := e.login()
	for i := 0; i < 110; i++ {
		recordAudit(t, e, time.Now().UTC().Add(time.Duration(i)*time.Second), "admin", "127.0.0.1", "auth.login", "", audit.OK, nil)
	}
	rec, m := auditGet(t, e, cookie, "/api/audit?limit=500")
	if rec.Code != 200 {
		t.Fatalf("limit cap: %d %s", rec.Code, rec.Body.String())
	}
	entries, _ := m["entries"].([]any)
	if len(entries) != 100 || m["next_cursor"] == "" {
		t.Fatalf("limit cap: got %d next=%v", len(entries), m["next_cursor"])
	}
}

func TestAuditSettingsImpactAndEnvOverride(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	_, m := auditGet(t, e, cookie, "/api/audit/settings")
	if m["retention_days"].(float64) != 365 || m["source"] != "panel" || m["without_storage"] != "keep" || m["waiting"].(float64) != 0 {
		t.Fatalf("defaults: %v", m)
	}
	if archive := m["archive"].(map[string]any); archive["configured"] != false {
		t.Fatalf("archive: %v", archive)
	}
	if days, _ := m["allowed_days"].([]any); len(days) != 4 {
		t.Fatalf("allowed_days: %v", m["allowed_days"])
	}

	now := time.Now().UTC()
	recordAudit(t, e, now.AddDate(0, 0, -40), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)
	recordAudit(t, e, now.AddDate(0, 0, -41), "admin", "192.0.2.1", "site.delete", "s_old", audit.OK, nil)
	recordAudit(t, e, now.AddDate(0, 0, -10), "admin", "192.0.2.1", "site.update", "s_new", audit.OK, nil)

	_, impact := auditGet(t, e, cookie, "/api/audit/retention/impact?days=30")
	if impact["affected"].(float64) != 2 || impact["days"].(float64) != 30 || impact["without_storage"] != "keep" {
		t.Fatalf("impact 30: %v", impact)
	}
	_, impact = auditGet(t, e, cookie, "/api/audit/retention/impact?days=90")
	if impact["affected"].(float64) != 0 {
		t.Fatalf("impact 90: %v", impact)
	}
	if rec := e.do(req{method: "GET", path: "/api/audit/retention/impact?days=45", cookie: cookie}); rec.Code != 422 || errCode(t, rec) != "audit.retention_invalid" {
		t.Fatalf("impact invalid: %d %s", rec.Code, rec.Body.String())
	}

	put := func(body string) *httptest.ResponseRecorder {
		return e.do(req{method: "PUT", path: "/api/audit/settings", cookie: cookie, csrf: csrf, origin: origin, body: body})
	}
	if rec := put(`{"retention_days":45}`); rec.Code != 422 || errCode(t, rec) != "audit.retention_invalid" {
		t.Fatalf("invalid days: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(`{"without_storage":"bogus"}`); rec.Code != 422 || errCode(t, rec) != "audit.without_storage_invalid" {
		t.Fatalf("invalid policy: %d %s", rec.Code, rec.Body.String())
	}
	// A request with one valid and one invalid field saves nothing (atomic validation).
	if rec := put(`{"retention_days":30,"without_storage":"bogus"}`); rec.Code != 422 || errCode(t, rec) != "audit.without_storage_invalid" {
		t.Fatalf("half-valid update: %d %s", rec.Code, rec.Body.String())
	}
	prevDays, prevPolicy, err := e.s.auditRetentionSetting(context.Background())
	if err != nil || prevDays != 365 || prevPolicy != "keep" {
		t.Fatalf("settings changed by failed request: days=%d policy=%s err=%v", prevDays, prevPolicy, err)
	}
	rec := put(`{"retention_days":30,"without_storage":"keep"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"retention_days":30`) || !strings.Contains(rec.Body.String(), `"waiting":2`) {
		t.Fatalf("put settings: %d %s", rec.Code, rec.Body.String())
	}
	var jobsQueued int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobAuditRetention).Scan(&jobsQueued)
	if jobsQueued != 1 {
		t.Fatalf("shortening did not queue a retention run: %d", jobsQueued)
	}
	var payload string
	_ = e.s.db.R.QueryRow(`SELECT payload FROM jobs WHERE kind = ? AND state = 'queued'`, JobAuditRetention).Scan(&payload)
	if !strings.Contains(payload, `"full":true`) {
		t.Fatalf("on-demand job payload: %s", payload)
	}

	// Env override: panel changes are refused, policy stays editable.
	e2 := newEnvWith(t, func(c *config.Config) { c.AuditRetention = 720 * time.Hour })
	cookie2, csrf2 := e2.login()
	_, m2 := auditGet(t, e2, cookie2, "/api/audit/settings")
	if m2["source"] != "env" || m2["retention_days"].(float64) != 30 || m2["env_retention_days"].(float64) != 30 {
		t.Fatalf("env settings: %v", m2)
	}
	rec = e2.do(req{method: "PUT", path: "/api/audit/settings", cookie: cookie2, csrf: csrf2, origin: origin, body: `{"retention_days":90}`})
	if rec.Code != 422 || errCode(t, rec) != "audit.retention_env" {
		t.Fatalf("env override: %d %s", rec.Code, rec.Body.String())
	}
	rec = e2.do(req{method: "PUT", path: "/api/audit/settings", cookie: cookie2, csrf: csrf2, origin: origin, body: `{"without_storage":"delete"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"without_storage":"delete"`) {
		t.Fatalf("env policy change: %d %s", rec.Code, rec.Body.String())
	}
}

func storageEnv(t *testing.T) (*env, *s3fake.Server) {
	t.Helper()
	store := s3fake.New(t, time.Now)
	e := newEnvWith(t, func(c *config.Config) {
		c.S3Endpoint = store.URL
		c.S3Region = "auto"
		c.S3Bucket = s3fake.Bucket
		c.S3Prefix = "zs"
		c.S3AccessKey = "a"
		c.S3SecretKey = config.NewSecret("s")
	})
	return e, store
}

func TestAuditRetentionArchivesAndDownload(t *testing.T) {
	t.Parallel()
	e, store := storageEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	old1 := recordAudit(t, e, time.Date(2020, 1, 15, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, map[string]any{"path": "/old.html"})
	old2 := recordAudit(t, e, time.Date(2020, 1, 15, 11, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.delete", "s_old", audit.OK, nil)
	old3 := recordAudit(t, e, time.Date(2020, 2, 7, 12, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "auth.login", "", audit.OK, nil)

	// Store a mail secret through the API; the audit row must not contain it.
	const secret = "archive-leak-secret-123"
	mailBody := `{"primary":"smtp","fallback_enabled":false,"digest_enabled":true,"recipients":["admin@example.com"],"retention_days":180,"language":"en",` +
		`"smtp":{"host":"127.0.0.1","port":2525,"username":"user","tls":"starttls","from":"no-reply@example.com","password":"` + secret + `"},` +
		`"resend":{"from":"","api_key":""}}`
	mailBody = withVersion(mailBody, "version", e.mailVersion(t, cookie))
	if rec := e.do(req{method: "PUT", path: "/api/mail/settings", cookie: cookie, csrf: csrf, origin: origin, body: mailBody}); rec.Code != 200 {
		t.Fatalf("mail settings: %d %s", rec.Code, rec.Body.String())
	}
	secretEventID := recordAudit(t, e, time.Date(2020, 3, 3, 8, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "settings.update", "", audit.OK, map[string]any{"mail": true, "smtp_password_changed": true})
	if secretEventID == 0 {
		t.Fatal("secret event id")
	}
	// Update the mail settings audit row to an old date so it is archived too.
	if _, err := e.s.db.W.Exec(`UPDATE audit_log SET at = ?, action_group = 'settings' WHERE id = ?`, time.Date(2020, 3, 3, 8, 0, 0, 0, time.UTC).UnixMilli(), secretEventID); err != nil {
		t.Fatal(err)
	}

	res, err := e.s.runAuditRetention(ctx, true)
	if err != nil {
		t.Fatalf("retention: %v", err)
	}
	if res.Archived != 4 || res.Deleted != 4 || res.Months != 3 {
		t.Fatalf("retention result: %+v", res)
	}
	keys := store.Keys("zs/audit/")
	if len(keys) != 3 {
		t.Fatalf("archive keys: %v", keys)
	}
	wantKeys := map[string]bool{
		fmt.Sprintf("zs/audit/2020-01-%d-%d.jsonl.gz.enc", old1, old2):                   true,
		fmt.Sprintf("zs/audit/2020-02-%d-%d.jsonl.gz.enc", old3, old3):                   true,
		fmt.Sprintf("zs/audit/2020-03-%d-%d.jsonl.gz.enc", secretEventID, secretEventID): true,
	}
	for _, k := range keys {
		if !wantKeys[k] {
			t.Errorf("unexpected archive key %q (want %v)", k, wantKeys)
		}
	}
	var oldLeft int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE at < ?`, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()).Scan(&oldLeft)
	if oldLeft != 0 {
		t.Fatalf("old audit rows left: %d", oldLeft)
	}
	var recent int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE at >= ?`, time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()).Scan(&recent)
	if recent < 2 {
		t.Fatalf("recent audit rows lost: %d", recent)
	}

	// Listing and downloading.
	rec, m := auditGet(t, e, cookie, "/api/audit/archives")
	if rec.Code != 200 || m["configured"] != true {
		t.Fatalf("archives list: %d %s", rec.Code, rec.Body.String())
	}
	archives, _ := m["archives"].([]any)
	if len(archives) != 3 {
		t.Fatalf("archives: %v", m["archives"])
	}
	var marchName string
	for _, raw := range archives {
		a := raw.(map[string]any)
		name := a["name"].(string)
		if a["size"].(float64) <= 0 || a["month"] == "" {
			t.Fatalf("archive view: %v", a)
		}
		if strings.HasPrefix(name, "2020-03-") {
			marchName = name
		}
	}
	if marchName == "" {
		t.Fatal("march archive missing from list")
	}
	dl := e.do(req{method: "GET", path: "/api/audit/archives/" + marchName, cookie: cookie})
	if dl.Code != 200 || dl.Header().Get("Content-Type") != "application/gzip" ||
		!strings.Contains(dl.Header().Get("Content-Disposition"), `attachment; filename="audit-2020-03-`) {
		t.Fatalf("download: %d headers=%v body=%q", dl.Code, dl.Header(), dl.Body.String())
	}
	gz, err := gzip.NewReader(bytes.NewReader(dl.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var archived audit.Entry
	lines := 0
	for sc.Scan() {
		lines++
		if err := json.Unmarshal(sc.Bytes(), &archived); err != nil {
			t.Fatal(err)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if lines != 1 || archived.ID != secretEventID || archived.Action != "settings.update" {
		t.Fatalf("archive content: lines=%d entry=%+v", lines, archived)
	}
	rawDetails, _ := json.Marshal(archived.Details)
	if strings.Contains(string(rawDetails), secret) || strings.Contains(dl.Body.String(), secret) {
		t.Fatal("secret found in audit data/archive")
	}
	var leaked int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE ? OR target LIKE ?`, "%"+secret+"%", "%"+secret+"%").Scan(&leaked)
	if leaked != 0 {
		t.Fatal("secret stored in audit_log")
	}
	// The download itself is audited.
	var dlAudits int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'audit.archive_download' AND target = ? AND result = 'ok'`, marchName).Scan(&dlAudits)
	if dlAudits != 1 {
		t.Fatalf("download audit rows: %d", dlAudits)
	}

	// Corrupted archive in storage is refused.
	corruptName := strings.TrimPrefix(keys[1], "zs/audit/")
	store.Objects[keys[1]][10] ^= 1
	rec = e.do(req{method: "GET", path: "/api/audit/archives/" + corruptName, cookie: cookie})
	if rec.Code != 422 || errCode(t, rec) != "audit.archive_damaged" {
		t.Fatalf("corrupt archive: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/audit/archives/2020-04-1-2.jsonl.gz.enc", cookie: cookie}); rec.Code != 404 || errCode(t, rec) != "audit.archive_not_found" {
		t.Fatalf("missing archive: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/audit/archives/not-a-name", cookie: cookie}); rec.Code != 404 || errCode(t, rec) != "audit.archive_not_found" {
		t.Fatalf("bad archive name: %d %s", rec.Code, rec.Body.String())
	}

	// Backup retention must not touch audit archives.
	mgr := e.s.backups.Load()
	plan, err := mgr.Plan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range append(plan.Manifests, plan.Objects...) {
		if strings.Contains(k, "/audit/") {
			t.Fatalf("backup plan touches audit object %q", k)
		}
	}
	if _, err := mgr.Prune(ctx); err != nil {
		t.Fatal(err)
	}
	if len(store.Keys("zs/audit/")) != 3 {
		t.Fatalf("backup prune removed audit archives: %v", store.Keys("zs/audit/"))
	}
}

func TestAuditRetentionArchivesLateOldRowInTimeOrder(t *testing.T) {
	t.Parallel()
	e, store := storageEnv(t)
	_, _ = e.login()
	ctx := context.Background()
	// The second row is inserted later but has an older timestamp. The archive stream is
	// ordered by (at, id), so it ends with the smaller id; the delete bound and the archive
	// name must still cover both rows by their lowest and highest ids.
	newer := recordAudit(t, e, time.Date(2020, 1, 20, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_newer", audit.OK, nil)
	older := recordAudit(t, e, time.Date(2020, 1, 10, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_older", audit.OK, nil)
	if newer >= older {
		t.Fatalf("ids newer=%d older=%d", newer, older)
	}
	res, err := e.s.runAuditRetention(ctx, true)
	if err != nil {
		t.Fatalf("retention: %v", err)
	}
	if res.Archived != 2 || res.Deleted != 2 {
		t.Fatalf("retention result: %+v", res)
	}
	want := fmt.Sprintf("zs/audit/2020-01-%d-%d.jsonl.gz.enc", newer, older)
	keys := store.Keys("zs/audit/")
	if len(keys) != 1 || keys[0] != want {
		t.Fatalf("archive keys %v, want [%s]", keys, want)
	}
	var left int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id IN (?, ?)`, newer, older).Scan(&left)
	if left != 0 {
		t.Fatalf("rows left after archive: %d", left)
	}
}

func TestAuditRetentionFailedUploadOrVerifyDeletesNothing(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e, store := storageEnv(t)
	_, _ = e.login()
	ctx := context.Background()
	oldID := recordAudit(t, e, time.Date(2020, 1, 15, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)

	// Policy delete does not override the rule when storage is configured but fails.
	if _, err := e.s.db.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, 'delete', 0) ON CONFLICT(key) DO UPDATE SET value = 'delete'`, auditSettingWithoutStorage); err != nil {
		t.Fatal(err)
	}
	store.Fail = func(method, key string) int {
		if method == http.MethodPut && strings.Contains(key, "/audit/") {
			return http.StatusServiceUnavailable
		}
		return 0
	}
	if _, err := e.s.runAuditRetention(ctx, true); err == nil {
		t.Fatal("retention succeeded while upload failed")
	}
	var exists int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&exists)
	if exists != 1 {
		t.Fatal("old row deleted although upload failed")
	}

	// Upload succeeds but the verification download fails: still no deletion.
	store.Fail = func(method, key string) int {
		if method == http.MethodGet && strings.Contains(key, "/audit/") {
			return http.StatusServiceUnavailable
		}
		return 0
	}
	if _, err := e.s.runAuditRetention(ctx, true); err == nil {
		t.Fatal("retention succeeded while verification failed")
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&exists)
	if exists != 1 {
		t.Fatal("old row deleted although verification failed")
	}

	// A corrupt stored copy (wrong bytes) is also refused by the SHA check.
	store.Fail = nil
	keys := store.Keys("zs/audit/")
	if len(keys) != 1 {
		t.Fatalf("audit keys: %v", keys)
	}
	orig := append([]byte(nil), store.Objects[keys[0]]...)
	store.Objects[keys[0]] = append([]byte(nil), orig[:len(orig)-1]...)
	// Same size but flipped content: keep the HEAD size, change a byte.
	if len(orig) > 8 {
		corrupt := append([]byte(nil), orig...)
		corrupt[len(corrupt)/2] ^= 1
		store.Objects[keys[0]] = corrupt
	} else {
		// Tiny archive: pad with an invalid byte so only the SHA can catch it.
		store.Objects[keys[0]] = append(orig, 0)
	}
	store.Fail = nil
	// Make GetFile succeed with the corrupt bytes; PutFile will overwrite the same key
	// first, so corrupt the object after a successful upload is not easy; instead check the
	// SHA check directly by corrupting during the GET.
	store.Objects[keys[0]] = orig
	store.Fail = func(method, key string) int {
		if method == http.MethodPut && strings.Contains(key, "/audit/") {
			// accept PUT, then corrupt before GET in the callback below
			store.Fail = func(method, key string) int {
				if method == http.MethodGet && strings.Contains(key, "/audit/") {
					store.Objects[key][len(store.Objects[key])/2] ^= 1
				}
				return 0
			}
		}
		return 0
	}
	if _, err := e.s.runAuditRetention(ctx, true); err == nil {
		t.Fatal("retention succeeded with a corrupt stored copy")
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&exists)
	if exists != 1 {
		t.Fatal("old row deleted although the stored copy was corrupt")
	}

	// With storage working the retry deletes the row and keeps one archive file.
	store.Fail = nil
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatalf("retry: %v", err)
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&exists)
	if exists != 0 {
		t.Fatal("old row not deleted after successful archive")
	}
	if len(store.Keys("zs/audit/")) != 1 {
		t.Fatalf("archive duplicated: %v", store.Keys("zs/audit/"))
	}
}

func TestAuditRetentionWithoutStorageKeepAndDelete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	oldID := recordAudit(t, e, time.Date(2020, 1, 15, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)

	// Default policy: keep expired rows while no backup storage is configured.
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&n)
	if n != 1 {
		t.Fatal("row deleted with keep policy")
	}
	_, m := auditGet(t, e, cookie, "/api/audit/archives")
	if m["configured"] != false {
		t.Fatalf("archives without storage: %v", m)
	}
	rec := e.do(req{method: "GET", path: "/api/audit/archives/2020-01-1-2.jsonl.gz.enc", cookie: cookie})
	if rec.Code != 422 || errCode(t, rec) != "audit.storage_not_configured" {
		t.Fatalf("download without storage: %d %s", rec.Code, rec.Body.String())
	}

	// With keep + no storage the expired row is reported as waiting.
	_, settings := auditGet(t, e, cookie, "/api/audit/settings")
	if settings["waiting"].(float64) != 1 {
		t.Fatalf("waiting before delete policy: %v", settings)
	}
	// Choosing delete removes the expired rows in chunks without an archive and clears waiting.
	rec = e.do(req{method: "PUT", path: "/api/audit/settings", cookie: cookie, csrf: csrf, origin: origin, body: `{"without_storage":"delete"}`})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"waiting":0`) {
		t.Fatalf("policy update: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&n)
	if n != 0 {
		t.Fatal("row kept after delete policy run")
	}
	var recent int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'auth.login'`).Scan(&recent)
	if recent == 0 {
		t.Fatal("recent rows lost")
	}
}

func TestAuditArchiveCrashBetweenUploadAndDeleteIsIdempotent(t *testing.T) {
	t.Parallel()
	e, store := storageEnv(t)
	_, _ = e.login()
	ctx := context.Background()
	oldID := recordAudit(t, e, time.Date(2020, 1, 15, 10, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER block_audit_delete BEFORE DELETE ON audit_log
		BEGIN SELECT RAISE(ABORT, 'simulated crash'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.runAuditRetention(ctx, true); err == nil {
		t.Fatal("deletion should have failed")
	}
	var n int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&n)
	if n != 1 {
		t.Fatal("row deleted despite failure")
	}
	keys := store.Keys("zs/audit/")
	if len(keys) != 1 {
		t.Fatalf("archive after upload: %v", keys)
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER block_audit_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatal(err)
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id = ?`, oldID).Scan(&n)
	if n != 0 {
		t.Fatal("row not deleted on retry")
	}
	if got := store.Keys("zs/audit/"); len(got) != 1 || got[0] != keys[0] {
		t.Fatalf("retry created a second archive: %v", got)
	}
}

func TestAuditRetentionDailyOnlyFullyExpiredMonths(t *testing.T) {
	t.Parallel()
	e, store := storageEnv(t)
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	e.s.now = func() time.Time { return now }
	_, _ = e.login()
	ctx := context.Background()
	cutoff := now.Add(-365 * 24 * time.Hour)
	// A row in the cutoff month, before the cutoff time: expired, but the month is not over.
	rowAt := time.Date(cutoff.Year(), cutoff.Month(), 1, 0, 0, 0, 0, time.UTC)
	inCurrent := rowAt.Before(cutoff)
	if inCurrent {
		recordAudit(t, e, rowAt, "admin", "192.0.2.1", "site.create", "s_partial", audit.OK, nil)
	}
	// A row in a fully past month.
	recordAudit(t, e, time.Date(2000, 1, 10, 0, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_old", audit.OK, nil)

	if _, err := e.s.runAuditRetention(ctx, false); err != nil {
		t.Fatal(err)
	}
	if len(store.Keys("zs/audit/2000-01-")) != 1 {
		t.Fatalf("fully expired month not archived: %v", store.Keys("zs/audit/"))
	}
	if inCurrent {
		var partialLeft int
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE target = 's_partial'`).Scan(&partialLeft)
		if partialLeft != 1 {
			t.Fatal("daily run archived the partial cutoff month already")
		}
		if len(store.Keys(fmt.Sprintf("zs/audit/%s-", cutoff.Format("2006-01")))) != 0 {
			t.Fatal("daily run created an archive for the partial month")
		}
	}
	// On-demand (shortening or policy change) archives every expired row, including the
	// partial month.
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatal(err)
	}
	if inCurrent {
		var partialLeft int
		_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE target = 's_partial'`).Scan(&partialLeft)
		if partialLeft != 0 {
			t.Fatal("on-demand run did not archive the partial month")
		}
		if len(store.Keys(fmt.Sprintf("zs/audit/%s-", cutoff.Format("2006-01")))) != 1 {
			t.Fatalf("partial month archive missing: %v", store.Keys("zs/audit/"))
		}
	}
}

func TestAuditPartialChunkDeleteLeavesNoLossAndCreatesSecondArchive(t *testing.T) {
	e, store := storageEnv(t)
	_, _ = e.login()
	ctx := context.Background()
	id1 := recordAudit(t, e, time.Date(2020, 1, 10, 0, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_1", audit.OK, nil)
	id2 := recordAudit(t, e, time.Date(2020, 1, 11, 0, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_2", audit.OK, nil)
	id3 := recordAudit(t, e, time.Date(2020, 1, 12, 0, 0, 0, 0, time.UTC), "admin", "192.0.2.1", "site.create", "s_3", audit.OK, nil)
	oldBatch := auditDeleteBatch
	auditDeleteBatch = 1
	defer func() { auditDeleteBatch = oldBatch }()
	if _, err := e.s.db.W.Exec(fmt.Sprintf(`CREATE TRIGGER stop_second_delete BEFORE DELETE ON audit_log
		WHEN old.id = %d BEGIN SELECT RAISE(ABORT, 'partial crash'); END`, id2)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.runAuditRetention(ctx, true); err == nil {
		t.Fatal("partial deletion should fail")
	}
	// The first batch deleted id1; id2 and id3 remain; the first archive holds all three.
	var left int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id IN (?, ?, ?)`, id1, id2, id3).Scan(&left)
	if left != 2 {
		t.Fatalf("after partial delete: %d rows left", left)
	}
	keys := store.Keys("zs/audit/")
	if len(keys) != 1 || !strings.Contains(keys[0], fmt.Sprintf("2020-01-%d-%d", id1, id3)) {
		t.Fatalf("first archive: %v", keys)
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER stop_second_delete`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.runAuditRetention(ctx, true); err != nil {
		t.Fatal(err)
	}
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE id IN (?, ?, ?)`, id1, id2, id3).Scan(&left)
	if left != 0 {
		t.Fatalf("rows left after retry: %d", left)
	}
	keys = store.Keys("zs/audit/")
	if len(keys) != 2 {
		t.Fatalf("expected two archives (first full, remainder): %v", keys)
	}
	var foundSecond bool
	for _, k := range keys {
		if strings.Contains(k, fmt.Sprintf("2020-01-%d-%d", id2, id3)) {
			foundSecond = true
		}
	}
	if !foundSecond {
		t.Fatalf("remainder archive not created: %v", keys)
	}
}

// An archive written before the bound format still downloads, but an older-format file that is
// not audit entries (a database copy put in its place in the storage) is not served.
func TestOlderFormatAuditArchives(t *testing.T) {
	e, store := storageEnv(t)
	cookie, _ := e.login()
	older := func(content []byte) []byte {
		var gz bytes.Buffer
		zw := gzip.NewWriter(&gz)
		zw.Write(content)
		zw.Close()
		var out bytes.Buffer
		w, err := backup.EncryptStreamOlder(&out, e.s.key)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(gz.Bytes())
		w.Close()
		return out.Bytes()
	}
	store.Objects["zs/audit/2020-02-1-2.jsonl.gz.enc"] = older([]byte(`{"id":1,"at":"2020-02-01T10:00:00Z","actor":"admin","action":"site.create"}` + "\n"))
	store.Objects["zs/audit/2020-03-3-4.jsonl.gz.enc"] = older([]byte("SQLite format 3\x00 a database copy, not audit entries"))
	// A real older archive of February put under a May name.
	store.Objects["zs/audit/2020-05-1-2.jsonl.gz.enc"] = store.Objects["zs/audit/2020-02-1-2.jsonl.gz.enc"]
	if rec := e.do(req{method: "GET", path: "/api/audit/archives/2020-02-1-2.jsonl.gz.enc", cookie: cookie}); rec.Code != 200 {
		t.Fatalf("older audit archive: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/audit/archives/2020-03-3-4.jsonl.gz.enc", cookie: cookie}); rec.Code != 422 || errCode(t, rec) != "audit.archive_damaged" {
		t.Fatalf("database copy served as an audit archive: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "GET", path: "/api/audit/archives/2020-05-1-2.jsonl.gz.enc", cookie: cookie}); rec.Code != 422 || errCode(t, rec) != "audit.archive_damaged" {
		t.Fatalf("another month's archive served: %d %s", rec.Code, rec.Body.String())
	}
}
