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
	ctx, cancelAttempt := context.WithCancel(context.Background())
	defer cancelAttempt()
	release := make(chan struct{})
	defer close(release)
	f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		if call == 1 {
			cancelAttempt() // request received, no response before the client gives up
			<-release
			return
		}
		_, _ = fmt.Fprintf(w, `{"id":"re_%d"}`, call)
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	plain := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(plain); err != nil {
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
	if err := e.svc.Deliver(plain, msgID, 2); err != nil {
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
	ctx, cancelAttempt := context.WithCancel(context.Background())
	defer cancelAttempt()
	release := make(chan struct{})
	defer close(release)
	f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		if call == 1 {
			cancelAttempt() // request received, no response before the client gives up
			<-release
			return
		}
		_, _ = w.Write([]byte(`{"id":"late"}`))
	}}
	e, _ := setupResendEnv(t, f, resendSettings())
	plain := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(plain); err != nil {
		t.Fatal(err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	hits := f.count()
	e.now = e.now.Add(25 * time.Hour)
	if err := e.svc.Deliver(plain, msgID, 2); err != nil {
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
	res, err := e.svc.SendTest(ctx, "", "")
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
	if _, err := e.svc.SendTest(ctx, "", "not-an-email"); err == nil {
		t.Fatal("invalid recipient accepted")
	}
	var me *Error
	st := smtpSettings(smtpSrv.port())
	st.Primary = ""
	st.Recipients = []string{}
	e.saveSettings(st)
	_, err = e.svc.SendTest(ctx, "", "")
	if !errors.As(err, &me) || me.Code != "mail.no_recipients" {
		t.Fatalf("no recipients: %v", err)
	}
}

// Each service can be tried on its own, whatever the order is, and removed on its own.
func TestTestAndRemoveOneProvider(t *testing.T) {
	smtpSrv := startFakeSMTP(t, nil)
	f := &fakeResend{}
	st := resendSettings()
	st.SMTP = smtpSettings(smtpSrv.port()).SMTP
	st.FallbackEnabled = true
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	if res, err := e.svc.SendTest(ctx, ProviderSMTP, "a@example.com"); err != nil || res.Provider != ProviderSMTP || res.Outcome != "accepted" || f.count() != 0 {
		t.Fatalf("second service: %+v %v", res, err)
	}
	if res, err := e.svc.SendTest(ctx, "", "a@example.com"); err != nil || res.Provider != ProviderResend {
		t.Fatalf("default service: %+v %v", res, err)
	}
	got, err := e.svc.RemoveProvider(ctx, ProviderResend)
	if err != nil || got.Primary != ProviderSMTP || got.FallbackEnabled || got.Resend.Configured() || got.Resend.APIKeySet {
		t.Fatalf("after removing the first: %+v %v", got, err)
	}
	if _, err := e.svc.SendTest(ctx, ProviderResend, "a@example.com"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("removed service still sends: %v", err)
	}
	if got, err = e.svc.RemoveProvider(ctx, ProviderSMTP); err != nil || got.Primary != "" || got.SMTP.Configured() {
		t.Fatalf("after removing both: %+v %v", got, err)
	}
	if _, err := e.svc.RemoveProvider(ctx, "carrier-pigeon"); err == nil {
		t.Fatal("unknown service removed")
	}
}

func TestPruneRetentionKeepsCurrentPeriodMarkers(t *testing.T) {
	f := &fakeResend{}
	st := resendSettings()
	st.DigestEnabled = false // individual messages so each site has its own message
	e, _ := setupResendEnv(t, f, st)
	ctx := context.Background()
	e.addSite("s_1", "Alpha", "alpha.example.com", "2026-12-23")
	e.addSite("s_2", "Beta", "beta.example.com", "2026-12-23")
	e.addSite("s_3", "Gamma", "gamma.example.com", "2026-12-23")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	if _, err := e.svc.PlanReminders(ctx); err != nil {
		t.Fatal(err)
	}
	// Deliver s_1's pending message so there is an attempt to prune.
	var m1 int64
	if err := e.db.R.QueryRow(`SELECT m.id FROM mail_messages m JOIN notification_events e ON e.id = m.event_id WHERE e.site_id = 's_1'`).Scan(&m1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Deliver(ctx, m1, 1); err != nil {
		t.Fatal(err)
	}
	// s_2's expiry changes: its events now belong to an old period.
	e.setExpires("s_2", "2027-12-23")
	// s_3 is deleted.
	e.deleteSite("s_3")
	// Age every event, message and job beyond the retention window.
	old := e.now.Add(-200 * 24 * time.Hour).UnixMilli()
	for _, q := range []string{
		`UPDATE notification_events SET created_at = ?`,
		`UPDATE mail_messages SET created_at = ?`,
		`UPDATE mail_attempts SET started_at = ?`,
	} {
		if _, err := e.db.W.Exec(q, old); err != nil {
			t.Fatal(err)
		}
	}
	// Old-period events (s_2: 7 + 30 skipped) and deleted-site events (s_3: 7 + 30) are removed.
	n, err := e.svc.Prune(ctx, 180)
	if err != nil || n != 4 {
		t.Fatalf("prune deleted %d events, err %v", n, err)
	}
	var events, msgs, attempts int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM notification_events WHERE site_id = 's_1'`).Scan(&events)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM notification_events`).Scan(&events)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_messages`).Scan(&msgs)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_attempts`).Scan(&attempts)
	if events != 2 || msgs != 0 || attempts != 0 {
		t.Fatalf("after prune: events=%d messages=%d attempts=%d", events, msgs, attempts)
	}
	// The current-period markers of s_1 are still there, so the reminder is not repeated.
	res, err := e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("reminder repeated after retention: %+v", res)
	}
	if e.eventState("renewal:s_1:2026-12-23:7") != "pending" {
		t.Fatal("current-period marker lost")
	}
}

func TestPruneKeepsExpiredMarkerSoItDoesNotRepeat(t *testing.T) {
	f := &fakeResend{}
	e, _ := setupResendEnv(t, f, resendSettings())
	ctx := context.Background()
	e.addSite("s_1", "Old", "old.example.com", "2026-12-01")
	e.now = time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC) // 17 days after expiry
	res, err := e.svc.PlanReminders(ctx)
	if err != nil || res.Events != 1 || e.eventState("renewal:s_1:2026-12-01:expired") != "pending" {
		t.Fatalf("expired plan: %+v %v", res, err)
	}
	msgID := e.latestMessageID()
	if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
		t.Fatal(err)
	}
	if e.messageState(msgID) != "sent" {
		t.Fatalf("deliver expired notice: %s", e.messageState(msgID))
	}
	old := e.now.Add(-200 * 24 * time.Hour).UnixMilli()
	_, _ = e.db.W.Exec(`UPDATE notification_events SET created_at = ?`, old)
	_, _ = e.db.W.Exec(`UPDATE mail_messages SET created_at = ?`, old)
	if n, err := e.svc.Prune(ctx, 10); err != nil || n != 0 {
		t.Fatalf("prune deleted %d events: %v", n, err)
	}
	var msgs, attempts int
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_messages`).Scan(&msgs)
	_ = e.db.R.QueryRow(`SELECT count(*) FROM mail_attempts`).Scan(&attempts)
	if msgs != 0 || attempts != 0 {
		t.Fatalf("old messages/attempts kept: %d/%d", msgs, attempts)
	}
	res, err = e.svc.PlanReminders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 0 || res.Messages != 0 {
		t.Fatalf("expired reminder repeated after retention: %+v", res)
	}
}

func TestUnknownBlocksFallbackAndEndsUncertain(t *testing.T) {
	t.Run("unknown then transient retries exhausted", func(t *testing.T) {
		attemptCtx, cancelAttempt := context.WithCancel(context.Background())
		defer cancelAttempt()
		release := make(chan struct{})
		defer close(release)
		f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
			if call == 1 {
				cancelAttempt() // request received, no response before the client gives up
				<-release
				return
			}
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
			attempt := ctx
			if k == 1 {
				attempt = attemptCtx
			}
			if err := e.svc.Deliver(attempt, msgID, k); err != nil {
				t.Fatal(err)
			}
			if k < 4 {
				if e.messageState(msgID) != "queued" {
					t.Fatalf("state after attempt %d: %s", k, e.messageState(msgID))
				}
				e.now = e.now.Add(retryDelays[k-1])
			}
		}
		attempts := e.attempts(msgID)
		if len(attempts) != 4 || attempts[0].Outcome.String != "timeout" || attempts[3].Outcome.String != "transient" {
			t.Fatalf("attempts: %+v", attempts)
		}
		if e.messageState(msgID) != "uncertain" {
			t.Fatalf("state should be uncertain, got %s", e.messageState(msgID))
		}
		smtpSrv.mu.Lock()
		msgs := smtpSrv.messages
		smtpSrv.mu.Unlock()
		if msgs != 0 {
			t.Fatalf("fallback used after an unknown outcome: smtp messages=%d", msgs)
		}
		var n int
		_ = e.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key = ?`, JobDeliver, fmt.Sprintf("mail.deliver:%d:5", msgID)).Scan(&n)
		if n != 0 {
			t.Fatal("a further attempt was scheduled after an unknown outcome")
		}
	})

	t.Run("unknown then provider-fault rejection", func(t *testing.T) {
		attemptCtx, cancelAttempt := context.WithCancel(context.Background())
		defer cancelAttempt()
		release := make(chan struct{})
		defer close(release)
		f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
			if call == 1 {
				cancelAttempt() // request received, no response before the client gives up
				<-release
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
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
		if err := e.svc.Deliver(attemptCtx, msgID, 1); err != nil {
			t.Fatal(err)
		}
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
			t.Fatal(err)
		}
		if e.messageState(msgID) != "uncertain" {
			t.Fatalf("state: %s", e.messageState(msgID))
		}
		attempts := e.attempts(msgID)
		if len(attempts) != 2 || attempts[1].Outcome.String != "rejected" || !attempts[1].ProviderFault {
			t.Fatalf("attempts: %+v", attempts)
		}
		smtpSrv.mu.Lock()
		msgs := smtpSrv.messages
		smtpSrv.mu.Unlock()
		if msgs != 0 {
			t.Fatal("fallback used after an unknown outcome")
		}
	})
}

func TestResendConflictHandling(t *testing.T) {
	t.Run("conflict after unknown is uncertain and not resent", func(t *testing.T) {
		attemptCtx, cancelAttempt := context.WithCancel(context.Background())
		defer cancelAttempt()
		release := make(chan struct{})
		defer close(release)
		f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
			switch call {
			case 1:
				cancelAttempt() // request received, no response before the client gives up
				<-release
			case 2:
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"message":"idempotency key conflict"}`))
			default:
				t.Errorf("unexpected request %d", call)
				_, _ = w.Write([]byte(`{"id":"late"}`))
			}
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
		if err := e.svc.Deliver(attemptCtx, msgID, 1); err != nil {
			t.Fatal(err)
		}
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
			t.Fatal(err)
		}
		if e.messageState(msgID) != "uncertain" {
			t.Fatalf("state: %s", e.messageState(msgID))
		}
		attempts := e.attempts(msgID)
		if len(attempts) != 2 || attempts[1].Outcome.String != "timeout" || !strings.Contains(attempts[1].Error, "conflict") {
			t.Fatalf("attempts: %+v", attempts)
		}
		if f.count() != 2 {
			t.Fatalf("resend hits: %d", f.count())
		}
		var n int
		_ = e.db.R.QueryRow(`SELECT count(*) FROM jobs WHERE kind = ? AND key = ?`, JobDeliver, fmt.Sprintf("mail.deliver:%d:3", msgID)).Scan(&n)
		if n != 0 {
			t.Fatal("another attempt was scheduled after the conflict")
		}
		smtpSrv.mu.Lock()
		msgs := smtpSrv.messages
		smtpSrv.mu.Unlock()
		if msgs != 0 {
			t.Fatal("fallback used")
		}
	})

	t.Run("concurrent conflict without prior unknown is transient", func(t *testing.T) {
		f := &fakeResend{handler: func(call int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
			if call == 1 {
				w.WriteHeader(http.StatusConflict)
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
		if err := e.svc.Deliver(ctx, msgID, 1); err != nil {
			t.Fatal(err)
		}
		attempts := e.attempts(msgID)
		if len(attempts) != 1 || attempts[0].Outcome.String != "transient" {
			t.Fatalf("attempt 1: %+v", attempts)
		}
		if e.messageState(msgID) != "queued" {
			t.Fatalf("state: %s", e.messageState(msgID))
		}
		if got := wait60s(e, fmt.Sprintf("mail.deliver:%d:2", msgID)); got != e.now.Add(time.Minute).UnixMilli() {
			t.Fatal("retry not scheduled with backoff")
		}
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Deliver(ctx, msgID, 2); err != nil {
			t.Fatal(err)
		}
		if e.messageState(msgID) != "sent" {
			t.Fatalf("state after retry: %s", e.messageState(msgID))
		}
	})
}
