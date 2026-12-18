package mail

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeResend struct {
	mu       sync.Mutex
	hits     int
	keys     []string
	subjects []string
	texts    []string
	recips   []string
	handler  func(call int, w http.ResponseWriter, r *http.Request, req resendRequest, key string, raw []byte)
}

func (f *fakeResend) start(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var req resendRequest
		_ = json.Unmarshal(raw, &req)
		key := r.Header.Get("Idempotency-Key")
		f.mu.Lock()
		f.hits++
		call := f.hits
		f.keys = append(f.keys, key)
		f.subjects = append(f.subjects, req.Subject)
		f.texts = append(f.texts, req.Text)
		if len(req.To) > 0 {
			f.recips = append(f.recips, req.To[0])
		}
		h := f.handler
		f.mu.Unlock()
		if h != nil {
			h(call, w, r, req, key, raw)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"id":"re_%d"}`, call)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (f *fakeResend) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *fakeResend) snapshotKeys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.keys...)
}

func resendSettings(recipients ...string) Settings {
	if len(recipients) == 0 {
		recipients = []string{"admin@example.com"}
	}
	return Settings{
		Primary:       ProviderResend,
		Recipients:    recipients,
		RetentionDays: 180,
		Language:      "en",
		DigestEnabled: true,
		Resend:        ResendConfig{From: "ZeroStack <no-reply@example.com>", APIKey: "re_test_key_123456"},
	}
}

func setupResendEnv(t *testing.T, f *fakeResend, settings Settings) (*testEnv, *httptest.Server) {
	t.Helper()
	srv := f.start(t)
	e := newTestEnv(t)
	e.svc.resendBaseURL = srv.URL
	e.saveSettings(settings)
	return e, srv
}

func TestPlanRemindersIdempotentCatchUpAndThresholds(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()

	// Down for weeks: 40 days before expiry nothing fires.
	e.addSite("s_1", "Alpha", "alpha.example.com", "2027-01-27")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // 40 days left
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("too early: %+v", res)
	}

	// Clock jumps to 5 days left: only the 7-day reminder is sent; 30 is skipped.
	e.now = time.Date(2027, 1, 22, 9, 0, 0, 0, time.UTC)
	res, err = e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || res.Skipped != 1 || res.Messages != 1 {
		t.Fatalf("catch-up: %+v", res)
	}
	if got := e.eventState("renewal:s_1:2027-01-27:7"); got != "pending" {
		t.Fatalf("7-day state %q", got)
	}
	if got := e.eventState("renewal:s_1:2027-01-27:30"); got != "skipped" {
		t.Fatalf("30-day state %q", got)
	}
	if e.eventCount("renewal:s_1:2027-01-27:1") != 0 {
		t.Fatal("1-day event created too early")
	}
	if n := e.countJobs(JobDeliver, "queued"); n != 1 {
		t.Fatalf("jobs queued: %d", n)
	}

	// Running the scheduler twice must not duplicate events, messages or jobs.
	res, err = e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("second run: %+v", res)
	}
	var msgs int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_messages`).Scan(&msgs)
	if msgs != 1 || e.countJobs(JobDeliver, "queued") != 1 {
		t.Fatalf("duplicates after rerun: messages=%d jobs=%d", msgs, e.countJobs(JobDeliver, "queued"))
	}

	// Next day: 4 days left, 7-day already exists -> nothing new.
	e.now = time.Date(2027, 1, 23, 9, 0, 0, 0, time.UTC)
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("daily rerun after threshold: %+v", res)
	}

	// 1 day left: the 1-day reminder fires.
	e.now = time.Date(2027, 1, 26, 9, 0, 0, 0, time.UTC)
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 1 || e.eventState("renewal:s_1:2027-01-27:1") != "pending" {
		t.Fatalf("1-day reminder: %+v", res)
	}

	// Day after expiry: one expired notice.
	e.now = time.Date(2027, 1, 28, 9, 0, 0, 0, time.UTC)
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 1 || e.eventState("renewal:s_1:2027-01-27:expired") != "pending" {
		t.Fatalf("expired reminder: %+v", res)
	}
	// The following days: no daily spam.
	e.now = time.Date(2027, 1, 29, 9, 0, 0, 0, time.UTC)
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("expired spam: %+v", res)
	}
}

func TestPlanRemindersNewPeriodAfterExtension(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_2", "Beta", "beta.example.com", "2026-12-25")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // 7 days left
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || e.eventState("renewal:s_2:2026-12-25:7") != "pending" {
		t.Fatalf("old period 7-day: %+v", res)
	}

	// Extend by one year: the new period fires 30/7/1 again.
	e.setExpires("s_2", "2027-12-25")
	e.now = time.Date(2027, 11, 25, 9, 0, 0, 0, time.UTC) // 30 days left
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 1 || e.eventState("renewal:s_2:2027-12-25:30") != "pending" {
		t.Fatalf("new period 30-day: %+v", res)
	}
	e.now = time.Date(2027, 12, 18, 9, 0, 0, 0, time.UTC) // 7 days
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 1 || e.eventState("renewal:s_2:2027-12-25:7") != "pending" {
		t.Fatalf("new period 7-day: %+v", res)
	}
	e.now = time.Date(2027, 12, 24, 9, 0, 0, 0, time.UTC) // 1 day
	res, _ = e.svc.PlanReminders(ctx)
	if res.Events != 1 || e.eventState("renewal:s_2:2027-12-25:1") != "pending" {
		t.Fatalf("new period 1-day: %+v", res)
	}
}

func TestPlanRemindersTodayExpiryFiresOneDay(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_3", "Gamma", "gamma.example.com", "2026-12-18")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // expires today
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 1 || e.eventState("renewal:s_3:2026-12-18:1") != "pending" {
		t.Fatalf("today expiry: %+v", res)
	}
	if e.eventState("renewal:s_3:2026-12-18:7") != "skipped" || e.eventState("renewal:s_3:2026-12-18:30") != "skipped" {
		t.Fatal("longer thresholds must be skipped")
	}
}

func TestPlanRemindersDigestWhenThreeSites(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings("admin@example.com", "ops@example.com"))
	ctx := context.Background()
	for i, id := range []string{"s_10", "s_11", "s_12"} {
		e.addSite(id, fmt.Sprintf("Site %d", i+1), fmt.Sprintf("s%d.example.com", i+1), "2026-12-23")
	}
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // 5 days left
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Digests != 1 || res.Digested != 3 || res.Events != 0 || res.Messages != 2 {
		t.Fatalf("digest plan: %+v", res)
	}
	for _, id := range []string{"s_10", "s_11", "s_12"} {
		key := "renewal:" + id + ":2026-12-23:7"
		if e.eventState(key) != "digested" {
			t.Fatalf("%s state %q", key, e.eventState(key))
		}
	}
	if e.eventState("digest:2026-12-18") != "pending" {
		t.Fatal("digest event missing")
	}
	// Digest payload keeps site ids so delivery can re-check each site.
	var payload string
	_ = e.db.R.QueryRow(`SELECT payload FROM notification_events WHERE key = 'digest:2026-12-18'`).Scan(&payload)
	var items []digestPayloadItem
	if err := json.Unmarshal([]byte(payload), &items); err != nil || len(items) != 3 || items[0].SiteID == "" {
		t.Fatalf("digest payload: %s err=%v", payload, err)
	}
	// Second run is idempotent.
	res, _ = e.svc.PlanReminders(ctx)
	if res.Digests != 0 || res.Messages != 0 || res.Events != 0 {
		t.Fatalf("digest rerun: %+v", res)
	}

	// Two sites are below the digest threshold: individual events.
	e2, _ := setupResendEnv(t, &fakeResend{}, resendSettings())
	e2.addSite("s_20", "A", "a.example.com", "2026-12-23")
	e2.addSite("s_21", "B", "b.example.com", "2026-12-23")
	e2.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	res, _ = e2.svc.PlanReminders(ctx)
	if res.Digests != 0 || res.Events != 2 || res.Messages != 2 {
		t.Fatalf("two sites: %+v", res)
	}
}

func TestPlanRemindersUsesConfiguredLanguage(t *testing.T) {
	f := &fakeResend{}
	st := resendSettings()
	st.Language = "tr"
	e, _ := setupResendEnv(t, f, st)
	e.addSite("s_30", "Delta", "delta.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(context.Background()); err != nil {
		t.Fatal(err)
	}
	subject := e.messageSubject(e.latestMessageID())
	if !strings.Contains(subject, "Delta adlı sitenin süresine 5 gün kaldı") {
		t.Fatalf("Turkish subject: %q", subject)
	}
}

func TestPlanRemindersSkipsWhenNoRecipientsOrProvider(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	e.addSite("s_40", "A", "a.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	st := resendSettings()
	st.Recipients = []string{}
	e.saveSettings(st)
	res, err := e.svc.PlanReminders(context.Background())
	if err != nil || res.Events != 0 {
		t.Fatalf("no recipients: %+v %v", res, err)
	}
}
