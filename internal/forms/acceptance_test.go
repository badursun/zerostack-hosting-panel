package forms

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// P12 §8: the mail service is down for a day; retries wait, and once it answers every
// message arrives exactly once. The real delivery loop runs against a controllable clock.
func TestAcceptanceMailDownForADayDeliversEveryMessageOnce(t *testing.T) {
	f := newFx(t)
	var up atomic.Bool
	_, smtp := f.withMail(t, func(int) string {
		if up.Load() {
			return "accept"
		}
		return "transient"
	})
	const count = 5
	ids := make([]int64, 0, count)
	for i := 1; i <= count; i++ {
		ids = append(ids, f.addWaiting(t, []Field{{Name: "message", Value: fmt.Sprintf("unique-marker-%d", i)}}))
	}
	now := func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	}
	start := now()
	recoverAt := start.Add(24 * time.Hour)
	// The first planned attempt at or after recovery is the one that must succeed.
	firstUpAttempt := 0
	firstUpAt := time.Time{}
	at := start
	for i := 0; i <= len(retryDelays); i++ {
		if !at.Before(recoverAt) {
			firstUpAttempt = i + 1
			firstUpAt = at
			break
		}
		if i == len(retryDelays) {
			break
		}
		at = at.Add(retryDelays[i])
	}
	if firstUpAttempt == 0 {
		t.Fatal("retry schedule gives up before the outage ends")
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		f.svc.Run(ctx)
		close(done)
	}()
	stopped := false
	defer func() {
		if !stopped {
			cancel()
			<-done
		}
	}()

	type state struct {
		state    string
		attempts int
		nextAt   int64
	}
	snapshot := func() []state {
		out := make([]state, len(ids))
		for i, id := range ids {
			st, att, na, _ := f.msgState(id)
			out[i] = state{state: st, attempts: att, nextAt: na}
		}
		return out
	}
	equal := func(a, b []state) bool {
		for i := range a {
			if a[i] != b[i] {
				return false
			}
		}
		return true
	}
	waitFor := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			if cond() {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s; states=%+v", what, snapshot())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// The loop makes its first attempt immediately; the provider is down, so it fails.
	waitFor("first failed attempt", func() bool {
		for _, st := range snapshot() {
			if st.state != StateWaiting || st.attempts < 1 {
				return false
			}
		}
		return true
	})
	for {
		cur := snapshot()
		allSent := true
		var next int64
		for _, st := range cur {
			if st.state != StateSent {
				allSent = false
			}
			if st.state == StateWaiting && st.nextAt > 0 && (next == 0 || st.nextAt < next) {
				next = st.nextAt
			}
		}
		if allSent {
			break
		}
		if !now().Before(recoverAt) {
			up.Store(true)
		}
		if next == 0 {
			t.Fatalf("waiting messages without a retry time: %+v", cur)
		}
		if next > now().UnixMilli() {
			f.advance(time.UnixMilli(next).Sub(now()))
			if !now().Before(recoverAt) {
				up.Store(true)
			}
		}
		before := snapshot()
		f.svc.wakeDelivery()
		waitFor("next delivery attempt", func() bool {
			cur := snapshot()
			if equal(before, cur) {
				return false
			}
			for _, st := range cur {
				if st.state == StateSending {
					return false
				}
			}
			return true
		})
	}
	cancel()
	<-done
	stopped = true
	if now().Before(recoverAt) {
		t.Fatalf("messages were sent before the day passed: %v", now())
	}

	for i, id := range ids {
		st, att, _, errText := f.msgState(id)
		var sentAt int64
		if err := f.store.R.QueryRow(`SELECT sent_at FROM form_messages WHERE id = ?`, id).Scan(&sentAt); err != nil {
			t.Fatal(err)
		}
		if st != StateSent || att != firstUpAttempt || sentAt != firstUpAt.UnixMilli() || errText != "" {
			t.Errorf("message %d: state=%s attempts=%d sent_at=%d err=%q; want sent on attempt %d at %d",
				i+1, st, att, sentAt, errText, firstUpAttempt, firstUpAt.UnixMilli())
		}
	}
	mails := smtp.snapshot()
	if len(mails) != 1 {
		t.Fatalf("provider accepted %d mails after recovery, want 1 (one batch)", len(mails))
	}
	text, _ := decodeMailParts(mails[0].data)
	for i := 1; i <= count; i++ {
		marker := fmt.Sprintf("unique-marker-%d", i)
		if got := countOccurrences(text, marker); got != 1 {
			t.Errorf("marker %q appears %d times in the delivered mail, want once", marker, got)
		}
	}
}

func countOccurrences(s, sub string) int {
	n := 0
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			n++
		}
	}
	return n
}
