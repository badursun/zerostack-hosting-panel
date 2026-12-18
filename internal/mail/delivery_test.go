package mail

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func smtpSettings(port int) Settings {
	return Settings{
		Primary:       ProviderSMTP,
		Recipients:    []string{"admin@example.com"},
		RetentionDays: 180,
		Language:      "en",
		DigestEnabled: true,
		SMTP: SMTPConfig{
			Host: "127.0.0.1", Port: port, TLS: TLSNone, From: "ZeroStack <no-reply@example.com>",
		},
	}
}

func wait60s(e *testEnv, key string) int64 {
	e.t.Helper()
	var ra int64
	if err := e.db.R.QueryRow(`SELECT run_after FROM jobs WHERE kind = ? AND key = ?`, JobDeliver, key).Scan(&ra); err != nil {
		e.t.Fatalf("job %s: %v", key, err)
	}
	return ra
}

func TestDeliveryTransientRetryThenAccepted(t *testing.T) {
	f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		if call == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"rate limited"}`))
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"re_%d"}`, call)
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	key := MessageKey(EventKey("s_1", "2026-12-23", "7"), "admin@example.com")
	if e.messageSubject(msgID) != "Alpha expires in 5 days" {
		t.Fatalf("subject %q", e.messageSubject(msgID))
	}

	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 1 || attempts[0].Outcome.String != "transient" {
		t.Fatalf("attempt 1: %+v", attempts)
	}
	if e.messageState(msgID) != "queued" {
		t.Fatalf("state after transient: %s", e.messageState(msgID))
	}
	jobKey := fmt.Sprintf("mail.deliver:%d:2", msgID)
	if got := wait60s(e, jobKey); got != e.now.Add(time.Minute).UnixMilli() {
		t.Fatalf("retry run_after %d, want %d", got, e.now.Add(time.Minute).UnixMilli())
	}

	e.now = e.now.Add(time.Minute)
	if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
		t.Fatal(err)
	}
	attempts = e.attempts(msgID)
	if len(attempts) != 2 || attempts[1].Outcome.String != "accepted" || attempts[1].ProviderMessageID != "re_2" {
		t.Fatalf("attempt 2: %+v", attempts)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state after accept: %s", e.messageState(msgID))
	}
	keys := f.snapshotKeys()
	if len(keys) != 2 || keys[0] != key || keys[1] != key {
		t.Fatalf("idempotency keys: %v want %s", keys, key)
	}
	f.mu.Lock()
	text := f.texts[1]
	f.mu.Unlock()
	if !strings.Contains(text, "23 December 2026") || !strings.Contains(text, "alpha.example.com") {
		t.Fatalf("rendered text: %q", text)
	}
	// An accepted message is never sent again.
	if err := e.svc.Deliver(ctx, msgID, 3); err != nil {
		t.Fatal(err)
	}
	if f.count() != 2 {
		t.Fatalf("sent again after accept: hits=%d", f.count())
	}
}

func TestDeliveryFallbackOnProviderFault(t *testing.T) {
	f := &fakeResend{handler: func(_ int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
	}}
	smtpSrv := startFakeSMTP(t, nil)
	st := resendSettings()
	st.FallbackEnabled = true
	st.SMTP = SMTPConfig{Host: "127.0.0.1", Port: smtpSrv.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"}
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()

	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 1 || attempts[0].Outcome.String != "rejected" || !attempts[0].ProviderFault {
		t.Fatalf("primary attempt: %+v", attempts)
	}
	jobKey := fmt.Sprintf("mail.deliver:%d:2", msgID)
	if got := wait60s(e, jobKey); got != e.now.UnixMilli() {
		t.Fatalf("fallback should be immediate: run_after=%d now=%d", got, e.now.UnixMilli())
	}
	if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
		t.Fatal(err)
	}
	attempts = e.attempts(msgID)
	if len(attempts) != 2 {
		t.Fatalf("attempts: %+v", attempts)
	}
	if attempts[1].Provider != ProviderSMTP || attempts[1].Outcome.String != "accepted" {
		t.Fatalf("fallback attempt: %+v", attempts[1])
	}
	if !attempts[1].FallbackOf.Valid || attempts[1].FallbackOf.Int64 != attempts[0].ID {
		t.Fatalf("fallback reference: %+v", attempts[1])
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	smtpSrv.mu.Lock()
	msgs := smtpSrv.messages
	smtpSrv.mu.Unlock()
	if msgs != 1 {
		t.Fatalf("smtp messages: %d", msgs)
	}
}

func TestDeliveryRejectedNonFaultDoesNotFallback(t *testing.T) {
	f := &fakeResend{handler: func(_ int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"message":"invalid recipient"}`))
	}}
	smtpSrv := startFakeSMTP(t, nil)
	st := resendSettings()
	st.FallbackEnabled = true
	st.SMTP = SMTPConfig{Host: "127.0.0.1", Port: smtpSrv.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"}
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "failed" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	var n int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key = ?`, JobDeliver, fmt.Sprintf("mail.deliver:%d:2", msgID)).Scan(&n)
	if n != 0 {
		t.Fatal("fallback was scheduled after a non-fault rejection")
	}
	smtpSrv.mu.Lock()
	msgs := smtpSrv.messages
	smtpSrv.mu.Unlock()
	if msgs != 0 || f.count() != 1 {
		t.Fatalf("sends: smtp=%d resend=%d", msgs, f.count())
	}
}

func TestDeliveryRetriesExhaustedThenFallback(t *testing.T) {
	f := &fakeResend{handler: func(_ int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		w.WriteHeader(http.StatusTooManyRequests)
	}}
	smtpSrv := startFakeSMTP(t, nil)
	st := resendSettings()
	st.FallbackEnabled = true
	st.SMTP = SMTPConfig{Host: "127.0.0.1", Port: smtpSrv.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"}
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	for k := 1; k <= 4; k++ {
		if err := e.svc.Deliver(ctx, msgID, k); err != nil {
			t.Fatal(err)
		}
		if k <= 3 {
			if e.messageState(msgID) != "queued" {
				t.Fatalf("attempt %d state: %s", k, e.messageState(msgID))
			}
			want := e.now.Add(retryDelays[k-1]).UnixMilli()
			if got := wait60s(e, fmt.Sprintf("mail.deliver:%d:%d", msgID, k+1)); got != want {
				t.Fatalf("backoff after attempt %d: got %d want %d", k, got, want)
			}
			e.now = e.now.Add(retryDelays[k-1])
		}
	}
	// After four transient attempts the fallback starts immediately.
	if e.messageState(msgID) != "queued" {
		t.Fatalf("state after exhaustion: %s", e.messageState(msgID))
	}
	if got := wait60s(e, fmt.Sprintf("mail.deliver:%d:5", msgID)); got != e.now.UnixMilli() {
		t.Fatal("fallback not immediate")
	}
	if err := e.svc.Deliver(ctx, msgID, 5); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 5 || attempts[4].Provider != ProviderSMTP || attempts[4].Outcome.String != "accepted" {
		t.Fatalf("attempts: %+v", attempts)
	}
	if attempts[4].FallbackOf.Int64 != attempts[3].ID || f.count() != 4 {
		t.Fatalf("fallback link / resend hits: %+v hits=%d", attempts[4], f.count())
	}
}

func TestDeliverySMTPUnknownNeverRetriesOrFallsBack(t *testing.T) {
	f := &fakeResend{}
	smtpSrv := startFakeSMTP(t, func(s *fakeSMTP) { s.dropAfterData = true })
	st := smtpSettings(smtpSrv.port())
	st.FallbackEnabled = true
	st.Resend = ResendConfig{From: "ZeroStack <no-reply@example.com>", APIKey: "re_key_1234567890"}
	e := newTestEnv(t)
	// Settings are saved before resendBaseURL matters; make sure the fallback would be hit.
	e.svc.resendBaseURL = "http://127.0.0.1:1"
	e.saveSettings(st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 1 || attempts[0].Outcome.String != "timeout" {
		t.Fatalf("attempts: %+v", attempts)
	}
	if e.messageState(msgID) != "uncertain" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	if e.countJobs(JobDeliver, "queued") != 1 { // only the original attempt-1 job from planning
		var keys []string
		rows, _ := e.db.R.Query(`SELECT key FROM jobs WHERE kind = ? AND state = 'queued'`, JobDeliver)
		for rows.Next() {
			var k string
			rows.Scan(&k)
			keys = append(keys, k)
		}
		rows.Close()
		t.Fatalf("unexpected follow-up jobs: %v", keys)
	}
	smtpSrv.mu.Lock()
	msgs := smtpSrv.messages
	smtpSrv.mu.Unlock()
	if msgs != 1 || f.count() != 0 {
		t.Fatalf("smtp=%d resend=%d", msgs, f.count())
	}
	// Calling again does nothing.
	if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
		t.Fatal(err)
	}
	if f.count() != 0 || len(e.attempts(msgID)) != 1 {
		t.Fatal("uncertain message was retried")
	}
}

func TestDeliveryResendUnknownRetrySameProviderWithKey(t *testing.T) {
	f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		if call == 1 {
			time.Sleep(200 * time.Millisecond)
		}
		_, _ = fmt.Fprintf(w, `{"id":"re_%d"}`, call)
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	e.svc.resendTimeout = 40 * time.Millisecond
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if a := e.attempts(msgID); len(a) != 1 || a[0].Outcome.String != "timeout" {
		t.Fatalf("attempt 1: %+v", a)
	}
	if e.messageState(msgID) != "queued" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	e.now = e.now.Add(time.Minute)
	if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 2 || attempts[1].Outcome.String != "accepted" {
		t.Fatalf("attempt 2: %+v", attempts)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	keys := f.snapshotKeys()
	if len(keys) < 2 || keys[0] != keys[1] {
		t.Fatalf("keys changed between unknown retries: %v", keys)
	}
}

func TestDeliveryResendUnknownNoRetryOutside24hWindow(t *testing.T) {
	f := &fakeResend{handler: func(_ int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte(`{"id":"late"}`))
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	e.svc.resendTimeout = 30 * time.Millisecond
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	hits := f.count()
	e.now = e.now.Add(25 * time.Hour)
	if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "uncertain" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	if f.count() != hits || len(e.attempts(msgID)) != 1 {
		t.Fatalf("resend called outside idempotency window: hits=%d attempts=%d", f.count(), len(e.attempts(msgID)))
	}
}

func TestCrashRecoveryInFlightBecomesUncertain(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	// Left in flight by a crash: message 'sending', attempt row outcome NULL.
	if _, err := e.svc.beginAttempt(ctx, msgID, ProviderResend, 1, sql.NullInt64{}, e.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "sending" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	attempts := e.attempts(msgID)
	if len(attempts) != 1 || attempts[0].Outcome.String != "timeout" {
		t.Fatalf("interrupted attempt: %+v", attempts)
	}
	if e.messageState(msgID) != "uncertain" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	if f.count() != 0 {
		t.Fatal("message resent after crash")
	}
}

func TestCrashRecoveryAfterOutcomeRecorded(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	id, err := e.svc.beginAttempt(ctx, msgID, ProviderResend, 1, sql.NullInt64{}, e.now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`UPDATE mail_attempts SET outcome = 'accepted', finished_at = ?, provider_message_id = 're_1' WHERE id = ?`,
		e.now.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	if f.count() != 0 {
		t.Fatal("message resent after recorded outcome")
	}
	var accepted int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_attempts WHERE message_id = ? AND outcome = 'accepted'`, msgID).Scan(&accepted)
	if accepted != 1 {
		t.Fatalf("accepted rows: %d", accepted)
	}
}

func TestDeliverySkipsChangedOrDeletedSite(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		mutate func(e *testEnv)
	}{
		{"expiry changed", func(e *testEnv) { e.setExpires("s_1", "2027-12-23") }},
		{"site deleted", func(e *testEnv) { e.deleteSite("s_1") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeResend{}
			e, _ := setupResendEnv(t, f, resendSettings())
			e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
			e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
			if _, err := e.svc.PlanReminders(ctx); err != nil {
				t.Fatal(err)
			}
			msgID := e.latestMessageID()
			tc.mutate(e)
			if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
				t.Fatal(err)
			}
			if e.messageState(msgID) != "failed" {
				t.Fatalf("state: %s", e.messageState(msgID))
			}
			if len(e.attempts(msgID)) != 0 || f.count() != 0 {
				t.Fatalf("sent queued reminder for changed site: attempts=%d hits=%d", len(e.attempts(msgID)), f.count())
			}
		})
	}
}

func TestDeliveryDigestRechecksSites(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	for i, id := range []string{"s_1", "s_2", "s_3"} {
		e.addSite(id, fmt.Sprintf("Site %d", i+1), fmt.Sprintf("s%d.example.com", i+1), "2026-12-23")
	}
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	e.deleteSite("s_1")
	e.setExpires("s_2", "2027-12-23")
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	f.mu.Lock()
	text, subject := f.texts[0], f.subjects[0]
	f.mu.Unlock()
	if !strings.Contains(text, "Site 3") || strings.Contains(text, "Site 1") || strings.Contains(text, "Site 2") {
		t.Fatalf("digest body: %q", text)
	}
	if !strings.Contains(subject, "1 sites") {
		t.Fatalf("digest subject not updated: %q", subject)
	}
	if e.messageSubject(msgID) != subject {
		t.Fatalf("stored subject %q != sent %q", e.messageSubject(msgID), subject)
	}

	// All digest sites gone: nothing is sent.
	f2 := &fakeResend{}
	e2, _ := setupResendEnv(t, f2, resendSettings())
	for i, id := range []string{"s_4", "s_5", "s_6"} {
		e2.addSite(id, fmt.Sprintf("Gone %d", i+1), fmt.Sprintf("g%d.example.com", i+1), "2026-12-23")
	}
	e2.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e2.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msg2 := e2.latestMessageID()
	for _, id := range []string{"s_4", "s_5", "s_6"} {
		e2.deleteSite(id)
	}
	if err := e2.svc.Deliver(ctx, msg2, 1); err != nil {
		t.Fatal(err)
	}
	if e2.messageState(msg2) != "failed" || f2.count() != 0 {
		t.Fatalf("state=%s hits=%d", e2.messageState(msg2), f2.count())
	}
}

func TestHeaderInjectionThroughSiteName(t *testing.T) {
	smtpSrv := startFakeSMTP(t, nil)
	e := newTestEnv(t)
	e.saveSettings(smtpSettings(smtpSrv.port()))
	ctx := context.Background()
	e.addSite("s_1", "Evil\r\nBcc: attacker@example.com", "evil.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("state: %s", e.messageState(msgID))
	}
	smtpSrv.mu.Lock()
	data := string(smtpSrv.data)
	smtpSrv.mu.Unlock()
	headers := strings.SplitN(data, "\r\n\r\n", 2)[0]
	if strings.Contains(strings.ToLower(headers), "\r\nbcc:") {
		t.Fatalf("header injection succeeded:\n%s", headers)
	}
	for _, line := range strings.Split(headers, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Fatalf("injected header line: %q", line)
		}
	}
}

func TestSendTestEmail(t *testing.T) {
	smtpSrv := startFakeSMTP(t, nil)
	e := newTestEnv(t)
	e.saveSettings(smtpSettings(smtpSrv.port()))
	ctx := context.Background()
	res, err := e.svc.SendTest(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "accepted" || res.Provider != ProviderSMTP {
		t.Fatalf("test result: %+v", res)
	}
	smtpSrv.mu.Lock()
	data := string(smtpSrv.data)
	smtpSrv.mu.Unlock()
	if !strings.Contains(data, "Subject: ZeroStack test e-mail") || !smtpSrv.hasCommand("RCPT TO:<admin@example.com>") {
		t.Fatalf("test mail content:\n%s", data)
	}
	if _, err := e.svc.SendTest(ctx, "not-an-email"); err == nil {
		t.Fatal("invalid recipient accepted")
	}
	var me *Error
	st := smtpSettings(smtpSrv.port())
	st.Primary = ""
	st.Recipients = []string{}
	e.saveSettings(st)
	_, err = e.svc.SendTest(ctx, "")
	if !errors.As(err, &me) || me.Code != "mail.no_recipients" {
		t.Fatalf("no recipients: %v", err)
	}
}

func TestPruneRetentionCascades(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.addSite("s_2", "Beta", "beta.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	// Deliver one message so there are attempts to cascade.
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	// Make the s_1 events (pending + skipped) old.
	old := e.now.Add(-200 * 24 * time.Hour).UnixMilli()
	if _, err := e.db.W.Exec(`UPDATE notification_events SET created_at = ? WHERE site_id = 's_1'`, old); err != nil {
		t.Fatal(err)
	}
	// Deliver the s_2 message too so both have attempts, then age only s_1's.
	var s2msg int64
	_ = e.db.R.QueryRow(`SELECT m.id FROM mail_messages m JOIN notification_events e ON e.id = m.event_id WHERE e.site_id = 's_2'`).Scan(&s2msg)
	if err := e.svc.Deliver(ctx, s2msg, 1); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.Prune(ctx, 180)
	if err != nil || n != 2 {
		t.Fatalf("prune deleted %d err %v", n, err)
	}
	var events, msgs, attempts int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM notification_events`).Scan(&events)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_messages`).Scan(&msgs)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_attempts`).Scan(&attempts)
	if events != 2 || msgs != 1 || attempts != 1 {
		t.Fatalf("after prune: events=%d messages=%d attempts=%d", events, msgs, attempts)
	}
}

func TestRecoverPendingAfterQueueLoss(t *testing.T) {
	f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		if call == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"re_%d"}`, call)
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.addSite("s_2", "Beta", "beta.example.com", "2026-12-23")
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	var m1, m2 int64
	if err := e.db.R.QueryRow(`SELECT id FROM mail_messages ORDER BY id LIMIT 1`).Scan(&m1); err != nil {
		t.Fatal(err)
	}
	if err := e.db.R.QueryRow(`SELECT id FROM mail_messages ORDER BY id DESC LIMIT 1`).Scan(&m2); err != nil {
		t.Fatal(err)
	}

	// Message m1: first attempt transient, then the jobs table is lost (as in P7 recovery).
	if err := e.svc.Deliver(ctx, m1, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(m1) != "queued" || len(e.attempts(m1)) != 1 {
		t.Fatalf("m1 after transient: state=%s attempts=%d", e.messageState(m1), len(e.attempts(m1)))
	}
	if _, err := e.db.W.Exec(`DELETE FROM jobs WHERE kind = ?`, JobDeliver); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RecoverPending(ctx); err != nil {
		t.Fatal(err)
	}
	// Both queued messages get a job again; the retry keeps its 1-minute backoff.
	if got := wait60s(e, fmt.Sprintf("mail.deliver:%d:2", m1)); got != e.now.Add(time.Minute).UnixMilli() {
		t.Fatalf("m1 retry run_after %d want %d", got, e.now.Add(time.Minute).UnixMilli())
	}
	_ = wait60s(e, fmt.Sprintf("mail.deliver:%d:1", m2)) // exists again (run_after is "now" in real time)
	// A second recovery does not schedule duplicates (job keys are unique).
	if n, err := e.svc.RecoverPending(ctx); err != nil || n != 0 {
		t.Fatalf("second recovery changed %d: %v", n, err)
	}
	e.now = e.now.Add(time.Minute)
	if err := e.svc.Deliver(ctx, m1, 2); err != nil {
		t.Fatal(err)
	}
	if e.messageState(m1) != "sent" {
		t.Fatalf("m1 state: %s", e.messageState(m1))
	}

	// In-flight attempt left by a crash/restored queue: becomes uncertain, never resent.
	e.addSite("s_3", "Gamma", "gamma.example.com", "2026-12-23")
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	var m3 int64
	if err := e.db.R.QueryRow(`SELECT id FROM mail_messages ORDER BY id DESC LIMIT 1`).Scan(&m3); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.beginAttempt(ctx, m3, ProviderResend, 1, sql.NullInt64{}, e.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`DELETE FROM jobs WHERE kind = ?`, JobDeliver); err != nil {
		t.Fatal(err)
	}
	hitsBefore := f.count()
	if _, err := e.svc.RecoverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if e.messageState(m3) != "uncertain" {
		t.Fatalf("in-flight message state: %s", e.messageState(m3))
	}
	att := e.attempts(m3)
	if len(att) != 1 || att[0].Outcome.String != "timeout" {
		t.Fatalf("interrupted attempt: %+v", att)
	}
	var n int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key = ?`, JobDeliver, fmt.Sprintf("mail.deliver:%d:2", m3)).Scan(&n)
	if n != 0 || f.count() != hitsBefore {
		t.Fatalf("uncertain message resent after recovery: jobs=%d hits=%d", n, f.count())
	}

	// State 'sending' with a recorded outcome: finalize/schedule without sending again.
	e.addSite("s_4", "Delta", "delta.example.com", "2026-12-23")
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	var m4 int64
	if err := e.db.R.QueryRow(`SELECT id FROM mail_messages ORDER BY id DESC LIMIT 1`).Scan(&m4); err != nil {
		t.Fatal(err)
	}
	id, err := e.svc.beginAttempt(ctx, m4, ProviderResend, 1, sql.NullInt64{}, e.now.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`UPDATE mail_attempts SET outcome = 'accepted', finished_at = ?, provider_message_id = 're_accepted' WHERE id = ?`,
		e.now.UnixMilli(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.W.Exec(`DELETE FROM jobs WHERE kind = ?`, JobDeliver); err != nil {
		t.Fatal(err)
	}
	hitsBefore = f.count()
	if _, err := e.svc.RecoverPending(ctx); err != nil {
		t.Fatal(err)
	}
	if e.messageState(m4) != "sent" || f.count() != hitsBefore {
		t.Fatalf("recorded outcome recovery: state=%s hits=%d", e.messageState(m4), f.count()-hitsBefore)
	}
}

func TestDelayedReminderUsesExpiredWording(t *testing.T) {
	e := newTestEnv(t)
	st := resendSettings()
	st.Resend.APIKey = "re_key_1234567890"
	e.now = time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC)
	msg := messageRow{
		ID: 1, Recipient: "admin@example.com", Threshold: "7", PeriodExpiresOn: "2026-12-20",
		SiteID: sql.NullString{String: "s_1", Valid: true}, SiteExists: true, SiteName: "Alpha",
		SiteDomain: "alpha.example.com", SiteExpires: "2026-12-20",
	}
	subject, text, _, skip, err := e.svc.renderForMessage(context.Background(), &msg, st)
	if err != nil || skip != "" {
		t.Fatalf("render: skip=%q err=%v", skip, err)
	}
	if !strings.Contains(subject, "expired") || !strings.Contains(text, "5 days ago") {
		t.Fatalf("delayed reminder wording: subject=%q text=%q", subject, text)
	}
}
