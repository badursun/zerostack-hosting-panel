package forms

import (
	"context"
	"fmt"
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
