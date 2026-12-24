package control

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
)

func TestAnalyzeCrashQuarantineAndRetry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "Quarantine", "quarantine.example.com")
	ctx := context.Background()
	raw, _ := json.Marshal(perfPayload{SiteID: id})

	q, err := e.s.crashQuarantine(ctx, JobAnalyze, raw)
	if err != nil || q {
		t.Fatalf("first crash: quarantine=%v err=%v", q, err)
	}
	q, err = e.s.crashQuarantine(ctx, JobAnalyze, raw)
	if err != nil || !q {
		t.Fatalf("second crash: quarantine=%v err=%v", q, err)
	}
	var crashes int
	var quarantinedAt *int64
	if err := e.s.db.R.QueryRow(`SELECT crashes, quarantined_at FROM job_quarantine WHERE kind = ? AND site_id = ?`, JobAnalyze, id).
		Scan(&crashes, &quarantinedAt); err != nil || crashes != 2 || quarantinedAt == nil {
		t.Fatalf("quarantine row: crashes=%d at=%v err=%v", crashes, quarantinedAt, err)
	}
	var audited int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'site.analyze_quarantined' AND target = ? AND result = 'failed'`, id).Scan(&audited); err != nil || audited != 1 {
		t.Fatalf("quarantine audit: %d %v", audited, err)
	}
	if err := e.s.analyzeDueJob(ctx, nil); err != nil {
		t.Fatal(err)
	}
	var jobs int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobAnalyze).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("quarantined site was scheduled: %d %v", jobs, err)
	}
	rec := e.do(req{method: "GET", path: "/api/sites/" + id + "/performance", cookie: cookie})
	if rec.Code != 200 {
		t.Fatalf("performance view: %d %s", rec.Code, rec.Body.String())
	}
	var view struct {
		Quarantined map[string]bool `json:"quarantined"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if !view.Quarantined[JobAnalyze] {
		t.Fatalf("quarantined view: %s", rec.Body.String())
	}

	// A manual run clears the quarantine and queues the job again.
	rec = e.do(req{method: "POST", path: "/api/sites/" + id + "/analyze", cookie: cookie, csrf: csrf, origin: origin, body: "{}"})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("manual analyze: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM job_quarantine WHERE kind = ? AND site_id = ?`, JobAnalyze, id).Scan(&crashes); err != nil || crashes != 0 {
		t.Fatalf("quarantine not cleared: %d %v", crashes, err)
	}
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobAnalyze).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("manual retry queued jobs: %d %v", jobs, err)
	}
}

func TestAnalyzeQuarantineEndsWithNewContent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "NewContent", "newcontent.example.com")
	raw, _ := json.Marshal(perfPayload{SiteID: id})
	_, _ = e.s.crashQuarantine(context.Background(), JobAnalyze, raw)
	_, _ = e.s.crashQuarantine(context.Background(), JobAnalyze, raw)
	if _, err := e.s.db.W.Exec(`UPDATE sites SET current_generation = current_generation + 1 WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if err := e.s.analyzeDueJob(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	var jobs int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND state = 'queued'`, JobAnalyze).Scan(&jobs); err != nil || jobs != 1 {
		t.Fatalf("new content did not allow scheduling: %d %v", jobs, err)
	}
}

func TestSuccessfulJobResetsCrashCount(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "CrashReset", "crashreset.example.com")
	raw, _ := json.Marshal(perfPayload{SiteID: id})
	if q, err := e.s.crashQuarantine(ctx, JobAnalyze, raw); err != nil || q {
		t.Fatalf("first crash: quarantine=%v err=%v", q, err)
	}
	e.s.jobs.Register(jobs.Kind{Name: JobAnalyze, MaxAttempts: 2, Handler: func(context.Context, json.RawMessage) error { return nil }})
	if _, err := e.s.jobs.Enqueue(ctx, JobAnalyze, "analyze:"+id, perfPayload{SiteID: id}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := e.s.db.R.QueryRow(`SELECT count(*) FROM job_quarantine WHERE kind = ? AND site_id = ?`, JobAnalyze, id).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("crash count kept after success: rows=%d err=%v", rows, err)
	}
	if q, err := e.s.crashQuarantine(ctx, JobAnalyze, raw); err != nil || q {
		t.Fatalf("crash after reset: quarantine=%v err=%v", q, err)
	}
	if err := e.s.db.R.QueryRow(`SELECT crashes FROM job_quarantine WHERE kind = ? AND site_id = ?`, JobAnalyze, id).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("crash count after success was not reset: crashes=%d err=%v", rows, err)
	}
}
