package forms

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestEncryptedFieldSizeUsesTextSize(t *testing.T) {
	f := newFx(t)
	_, size, err := f.svc.encryptFields(testSite, []Field{{Name: "message", Value: strings.Repeat("<", 1000)}})
	if err != nil {
		t.Fatal(err)
	}
	if size > 1200 {
		t.Fatalf("stored size %d for 1000 characters; HTML characters must not inflate the bound", size)
	}
}

func TestQuarantineEvictionKeepsOldHeldMessages(t *testing.T) {
	f := newFx(t)
	now := f.now.UnixMilli()
	ctx := context.Background()
	for i := 0; i < 40; i++ {
		m := Message{SiteID: testSite, ReceivedAt: now + int64(i), State: StateQuarantine, Reason: "no_token", Size: 10, IPHash: fmt.Sprintf("real-%d", i)}
		if _, err := f.store.insertMessage(ctx, &m, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 80; i++ {
		m := Message{SiteID: testSite, ReceivedAt: now + 1000 + int64(i), State: StateQuarantine, Reason: "no_token", Size: 15000,
			IPHash: fmt.Sprintf("spam-%d", i%4)}
		if _, err := f.store.insertMessage(ctx, &m, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	var left int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ? AND ip_hash LIKE 'real-%'`, testSite).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 40 {
		t.Fatalf("held messages from distinct visitors left = %d, want 40", left)
	}
}

func TestQuarantineEvictionProtectsSiteLimitFromNoToken(t *testing.T) {
	f := newFx(t)
	now := f.now.UnixMilli()
	ctx := context.Background()
	m := Message{SiteID: testSite, ReceivedAt: now, State: StateQuarantine, Reason: "site_limit", Size: 10, IPHash: "customer"}
	if _, err := f.store.insertMessage(ctx, &m, []byte("x")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 99; i++ {
		spam := Message{SiteID: testSite, ReceivedAt: now + 1 + int64(i), State: StateQuarantine, Reason: "links", Size: 15000, IPHash: "spam"}
		if _, err := f.store.insertMessage(ctx, &spam, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	incoming := Message{SiteID: testSite, ReceivedAt: now + 500, State: StateQuarantine, Reason: "no_token", Size: 15000, IPHash: "attacker"}
	if _, err := f.store.insertMessage(ctx, &incoming, []byte("x")); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ? AND reason = 'site_limit'`, testSite).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if kept != 1 {
		t.Fatalf("site_limit message lost under no-token flood: %d", kept)
	}
}

func TestQuarantineFullOfDifferentSendersRefusesInsteadOfDropping(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	now := f.now.UnixMilli()
	for i := 0; i < MaxQuarantinePerSite; i++ {
		m := Message{SiteID: testSite, ReceivedAt: now + int64(i), State: StateQuarantine, Reason: "no_token", Size: 20, IPHash: fmt.Sprintf("sender-%d", i)}
		if _, err := f.store.insertMessage(ctx, &m, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	var before int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ?`, testSite).Scan(&before); err != nil {
		t.Fatal(err)
	}
	rec := f.do(http.MethodPost, "/_zerostack/form", "message=real+visitor", func(r *http.Request) {
		r.RemoteAddr = "192.0.2.10:1"
	})
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "form.unavailable") {
		t.Fatalf("visitor when quarantine is full of single senders: %d %s", rec.Code, rec.Body.String())
	}
	var after int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ?`, testSite).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Fatalf("quarantine rows changed from %d to %d while refusing", before, after)
	}
}

func TestQuarantineFullOfSiteLimitRefusesNoTokenVisitorVisibly(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	now := f.now.UnixMilli()
	for i := 0; i < MaxQuarantinePerSite; i++ {
		m := Message{SiteID: testSite, ReceivedAt: now + int64(i), State: StateQuarantine, Reason: "site_limit", Size: 20, IPHash: fmt.Sprintf("holder-%d", i)}
		if _, err := f.store.insertMessage(ctx, &m, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	rec := f.do(http.MethodPost, "/_zerostack/form", "message=no+javascript", func(r *http.Request) {
		r.RemoteAddr = "192.0.2.10:1"
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	})
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "form.unavailable") {
		t.Fatalf("no-token visitor when site-limit records fill quarantine: %d %s", rec.Code, rec.Body.String())
	}
	var stored int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE reason = 'no_token'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 0 {
		t.Fatalf("no-token visitor message was stored silently: %d", stored)
	}
}

// D11: a deleted site keeps no form data until the general retention passes; its messages, mail
// log, counts and Turnstile secret go at the next prune (the panel also removes them when the
// site is deleted).
func TestDeletedSiteFormDataAndSecretAreRemoved(t *testing.T) {
	f := newFx(t)
	f.settings(`{"retention_days":7}`)
	rec := f.do(http.MethodPost, pathForm, formBody("message", "personal"), nil)
	if rec.Code != http.StatusOK && rec.Code != http.StatusSeeOther {
		t.Fatalf("form post: %d %s", rec.Code, rec.Body.String())
	}
	ctx := context.Background()
	if err := f.box.Set(ctx, TurnstileSecretName(testSite), "secret"); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ?`, testSite).Scan(&before); err != nil || before == 0 {
		t.Fatalf("no message stored: %d %v", before, err)
	}
	if _, err := f.main.W.Exec(`UPDATE sites SET deleted_at = ? WHERE id = ?`, f.now.UnixMilli(), testSite); err != nil {
		t.Fatal(err)
	}
	st, err := f.svc.Prune(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"form_messages", "form_mail_log", "form_trap_counts", "form_turnstile_health"} {
		var left int
		if err := f.store.R.QueryRow(`SELECT count(*) FROM `+table+` WHERE site_id = ?`, testSite).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != 0 {
			t.Fatalf("deleted site kept %d rows in %s", left, table)
		}
	}
	if st.Deleted < int64(before) {
		t.Fatalf("prune counted %d deleted, want %d", st.Deleted, before)
	}
	if _, err := f.box.Get(ctx, TurnstileSecretName(testSite)); err == nil {
		t.Fatal("deleted site kept its Turnstile secret")
	}
}

// D10: sites flooded with messages cannot use up the day's form mails; the last part of the
// day's share is kept for sites that sent little so far.
func TestBusySitesLeaveTheQuietSitesTheirMails(t *testing.T) {
	f := newFx(t)
	m, smtp := f.withMail(t, nil)
	ctx := context.Background()
	st, err := m.LoadSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	st.FormMailsPerDay = 20 // 16 for form mails; busy sites stop at 13
	if _, err := m.UpdateSettings(ctx, st); err != nil {
		t.Fatal(err)
	}
	const busy = "s_10000000000000000009"
	if _, err := f.main.W.Exec(`INSERT INTO sites (id, name, state, opens_on, expires_on, current_generation, created_at, updated_at, owner_email, forms_enabled, forms_settings)
		VALUES (?, 'Busy', 'active', '2026-01-01', '2030-01-01', 1, 1, 1, 'busy@example.com', 1, '{}')`, busy); err != nil {
		t.Fatal(err)
	}
	now := f.svc.now().UnixMilli()
	for range 13 {
		if _, err := f.store.W.Exec(`INSERT INTO form_mail_log (site_id, sent_at, recipients) VALUES (?, ?, 1)`, busy, now); err != nil {
			t.Fatal(err)
		}
	}
	add := func(site string) {
		enc, size, _ := f.svc.encryptFields(site, []Field{{"message", "hello " + site}})
		msg := Message{SiteID: site, ReceivedAt: now, State: StateWaiting, NextAt: now, Size: int64(size)}
		if _, err := f.store.insertMessage(ctx, &msg, enc); err != nil {
			t.Fatal(err)
		}
	}
	add(busy)
	add(testSite)
	if _, err := f.svc.DeliverDue(ctx); err != nil {
		t.Fatal(err)
	}
	state := func(site string) string {
		var s string
		if err := f.store.R.QueryRow(`SELECT state FROM form_messages WHERE site_id = ?`, site).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if state(testSite) != StateSent || state(busy) != StateWaiting || len(smtp.snapshot()) != 1 {
		t.Fatalf("quiet site %s, busy site %s, mails %d", state(testSite), state(busy), len(smtp.snapshot()))
	}
	for _, c := range []struct {
		formDay, siteDay int
		want             bool
	}{{0, 0, true}, {12, 5, true}, {13, 1, true}, {13, 2, false}, {15, 0, true}} {
		if got := siteMailAllowed(st, c.formDay, c.siteDay); got != c.want {
			t.Errorf("siteMailAllowed(%d, %d) = %v", c.formDay, c.siteDay, got)
		}
	}
}
