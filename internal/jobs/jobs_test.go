package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

func newRunner(t *testing.T) (*Runner, *db.DB, *time.Time) {
	d, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "z.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	rn := NewRunner(d.W, d.R, slog.New(slog.NewTextHandler(io.Discard, nil)))
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	rn.now = func() time.Time { return now }
	return rn, d, &now
}

func TestRetryBackoffAndPermanentFailure(t *testing.T) {
	rn, _, now := newRunner(t)
	ctx := context.Background()
	var calls atomic.Int32
	rn.Register(Kind{Name: "flaky", MaxAttempts: 3, Handler: func(context.Context, json.RawMessage) error {
		if calls.Add(1) < 3 {
			return errors.New("transient")
		}
		return nil
	}})
	rn.Register(Kind{Name: "broken", Handler: func(context.Context, json.RawMessage) error {
		return Permanent(errors.New("bad input"))
	}})
	id, _ := rn.Enqueue(ctx, "flaky", "", nil, time.Time{})
	bid, _ := rn.Enqueue(ctx, "broken", "", nil, time.Time{})
	for range 3 {
		rn.RunOnce(ctx)
		*now = now.Add(time.Hour)
	}
	if j, _ := rn.Get(ctx, id); j.State != "done" || j.Attempts != 3 {
		t.Fatalf("flaky: %+v", j)
	}
	if j, _ := rn.Get(ctx, bid); j.State != "failed" || j.Attempts != 1 || j.LastError != "bad input" {
		t.Fatalf("broken: %+v", j)
	}
}

func TestKeyDeduplicationAndCrashRecovery(t *testing.T) {
	rn, d, now := newRunner(t)
	ctx := context.Background()
	var runs atomic.Int32
	rn.Register(Kind{Name: "once", Lease: time.Minute, Handler: func(context.Context, json.RawMessage) error {
		runs.Add(1)
		return nil
	}})
	if _, err := rn.Enqueue(ctx, "once", "k1", nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := rn.Enqueue(ctx, "once", "k1", nil, time.Time{}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate key: %v", err)
	}
	// Simulate a crash: the job was claimed (running, leased) but never finished.
	d.W.ExecContext(ctx, `UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?`, now.Add(time.Minute).UnixMilli())
	rn.RunOnce(ctx)
	if runs.Load() != 0 {
		t.Fatal("job with a live lease was run again")
	}
	*now = now.Add(2 * time.Minute)
	rn.RunOnce(ctx)
	if runs.Load() != 1 {
		t.Fatalf("expired lease not recovered (runs=%d)", runs.Load())
	}
	// Once done, the key can be used again.
	if _, err := rn.Enqueue(ctx, "once", "k1", nil, time.Time{}); err != nil {
		t.Fatalf("key reuse after completion: %v", err)
	}
}

func TestConcurrencyLimit(t *testing.T) {
	rn, _, _ := newRunner(t)
	rn.now = time.Now
	rn.Poll = 10 * time.Millisecond
	var active, peak atomic.Int32
	done := make(chan struct{}, 10)
	rn.Register(Kind{Name: "exclusive", Concurrency: 1, Handler: func(context.Context, json.RawMessage) error {
		n := active.Add(1)
		if n > peak.Load() {
			peak.Store(n)
		}
		time.Sleep(20 * time.Millisecond)
		active.Add(-1)
		done <- struct{}{}
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	for range 4 {
		rn.Enqueue(ctx, "exclusive", "", nil, time.Time{})
	}
	go rn.Run(ctx)
	for range 4 {
		<-done
	}
	cancel()
	if peak.Load() != 1 {
		t.Fatalf("concurrency limit exceeded: %d", peak.Load())
	}
}

func TestScheduleNext(t *testing.T) {
	ist, _ := time.LoadLocation("Europe/Istanbul")
	s := Schedule{Kind: "backup", Daily: &TimeOfDay{3, 0}, Location: ist}
	at, key := s.next(time.Date(2026, 12, 17, 2, 0, 0, 0, ist))
	if !at.Equal(time.Date(2026, 12, 17, 3, 0, 0, 0, ist)) || key != "backup@2026-12-17" {
		t.Fatalf("before time: %v %s", at, key)
	}
	at, key = s.next(time.Date(2026, 12, 17, 3, 0, 0, 0, ist))
	if !at.Equal(time.Date(2026, 12, 18, 3, 0, 0, 0, ist)) || key != "backup@2026-12-18" {
		t.Fatalf("at time: %v %s", at, key)
	}
	e := Schedule{Kind: "prune", Every: time.Hour}
	at, _ = e.next(time.Date(2026, 1, 1, 10, 30, 0, 0, time.UTC))
	if !at.Equal(time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)) {
		t.Fatalf("every: %v", at)
	}
}
