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
