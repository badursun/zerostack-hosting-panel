package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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

func TestOrphanedJobRecoveredImmediatelyWhenOwnerIsGone(t *testing.T) {
	rn, d, now := newRunner(t)
	rn.LockDir = t.TempDir()
	ctx := context.Background()
	const old = "0123456789abcdef0123456789abcdef"
	oldLock := filepath.Join(rn.LockDir, ".jobs-"+old+".lock")
	if err := os.WriteFile(oldLock, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var runs atomic.Int32
	rn.Register(Kind{Name: "once", Lease: 10 * time.Minute, Handler: func(context.Context, json.RawMessage) error {
		runs.Add(1)
		return nil
	}})
	id, err := rn.Enqueue(ctx, "once", "", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?, runner = ? WHERE id = ?`,
		now.Add(10*time.Minute).UnixMilli(), old, id); err != nil {
		t.Fatal(err)
	}
	// The old process died: its lock file is no longer held. Recovery requeues it with the
	// normal retry backoff instead of waiting the lease out or crashing in a tight loop.
	if err := rn.recoverOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	var runAfter int64
	if err := d.R.QueryRow(`SELECT state, run_after FROM jobs WHERE id = ?`, id).Scan(&state, &runAfter); err != nil {
		t.Fatal(err)
	}
	if state != "queued" || runAfter != now.Add(backoff(1)).UnixMilli() {
		t.Fatalf("recovered job before backoff: state=%s run_after=%d", state, runAfter)
	}
	if _, err := os.Stat(oldLock); !os.IsNotExist(err) {
		t.Fatalf("dead owner lock file was kept: %v", err)
	}
	*now = now.Add(backoff(1))
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("orphan ran %d times, want 1", runs.Load())
	}
	if j, _ := rn.Get(ctx, id); j.State != "done" || j.Attempts != 2 {
		t.Fatalf("recovered job: %+v", j)
	}
	t.Cleanup(func() { _ = rn.Close() })
}

func TestExhaustedOrphanAndQueuedJobFailWithoutRunning(t *testing.T) {
	rn, d, now := newRunner(t)
	rn.LockDir = t.TempDir()
	ctx := context.Background()
	const old = "0123456789abcdef0123456789abcdef"
	lockPath := filepath.Join(rn.LockDir, ".jobs-"+old+".lock")
	if err := os.WriteFile(lockPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	var runs atomic.Int32
	rn.Register(Kind{Name: "once", MaxAttempts: 2, Lease: time.Minute, Handler: func(context.Context, json.RawMessage) error {
		runs.Add(1)
		return nil
	}})
	orphan, err := rn.Enqueue(ctx, "once", "", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`UPDATE jobs SET state = 'running', attempts = 2, max_attempts = 2, lease_until = ?, runner = ? WHERE id = ?`,
		now.Add(time.Minute).UnixMilli(), old, orphan); err != nil {
		t.Fatal(err)
	}
	if err := rn.recoverOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if j, _ := rn.Get(ctx, orphan); j.State != "failed" || j.Attempts != 2 || !strings.Contains(j.LastError, "max attempts") {
		t.Fatalf("exhausted orphan: %+v", j)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("dead owner lock file was kept: %v", err)
	}
	queued, err := rn.Enqueue(ctx, "once", "exhausted", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`UPDATE jobs SET attempts = 2, max_attempts = 2 WHERE id = ?`, queued); err != nil {
		t.Fatal(err)
	}
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if j, _ := rn.Get(ctx, queued); j.State != "failed" || j.Attempts != 2 || !strings.Contains(j.LastError, "max attempts") {
		t.Fatalf("exhausted queued job: %+v", j)
	}
	if runs.Load() != 0 {
		t.Fatalf("exhausted jobs ran %d times", runs.Load())
	}
	t.Cleanup(func() { _ = rn.Close() })
}

func TestLiveOwnerJobIsNotReclaimedOrRunTwice(t *testing.T) {
	rn, d, now := newRunner(t)
	rn.LockDir = t.TempDir()
	ctx := context.Background()
	const old = "abcdef0123456789abcdef0123456789"
	oldLock := filepath.Join(rn.LockDir, ".jobs-"+old+".lock")
	lock, err := os.OpenFile(oldLock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := tryFlock(lock)
	if err != nil || !ok {
		t.Fatalf("old owner lock: %v %v", ok, err)
	}
	closed := false
	releaseOld := func() {
		if !closed {
			closed = true
			_ = unlockFlock(lock)
			_ = lock.Close()
		}
	}
	defer releaseOld()
	var runs atomic.Int32
	rn.Register(Kind{Name: "once", Lease: 10 * time.Minute, Handler: func(context.Context, json.RawMessage) error {
		runs.Add(1)
		return nil
	}})
	id, _ := rn.Enqueue(ctx, "once", "", nil, time.Time{})
	if _, err := d.W.Exec(`UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?, runner = ? WHERE id = ?`,
		now.Add(10*time.Minute).UnixMilli(), old, id); err != nil {
		t.Fatal(err)
	}
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 0 {
		t.Fatal("job of a live owner ran again")
	}
	if j, _ := rn.Get(ctx, id); j.State != "running" || j.Attempts != 1 {
		t.Fatalf("live job changed: %+v", j)
	}
	// Once the old process is gone (its lock released), recovery requeues it with the
	// retry backoff instead of restarting it in a tight loop.
	releaseOld()
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 0 {
		t.Fatal("recovered job ignored the retry backoff")
	}
	*now = now.Add(backoff(1))
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("job after owner died ran %d times, want 1", runs.Load())
	}
	t.Cleanup(func() { _ = rn.Close() })
}

func TestTwoRunnersDoNotRunTheSameJob(t *testing.T) {
	rnA, d, _ := newRunner(t)
	lockDir := t.TempDir()
	rnA.LockDir = lockDir
	rnB := NewRunner(d.W, d.R, slog.New(slog.NewTextHandler(io.Discard, nil)))
	rnB.now = rnA.now
	rnB.LockDir = lockDir
	ctx := context.Background()
	var runs atomic.Int32
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	handler := func(context.Context, json.RawMessage) error {
		runs.Add(1)
		started <- struct{}{}
		<-release
		return nil
	}
	rnA.Register(Kind{Name: "once", Lease: time.Minute, Handler: handler})
	rnB.Register(Kind{Name: "once", Lease: time.Minute, Handler: handler})
	id, err := rnA.Enqueue(ctx, "once", "", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		rnA.Run(runCtx)
		close(done)
	}()
	t.Cleanup(cancel)
	<-started
	// A second runner starts while the first is still executing: it must leave the live job
	// alone, even though it is running and has a lease.
	if err := rnB.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("job ran %d times while first runner was active", runs.Load())
	}
	if j, _ := rnA.Get(ctx, id); j.State != "running" {
		t.Fatalf("job state while running: %+v", j)
	}
	close(release)
	deadline := time.Now().Add(3 * time.Second)
	for {
		j, _ := rnA.Get(ctx, id)
		if j.State == "done" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job did not finish: %+v", j)
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if err := rnB.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("same job ran %d times, want 1", runs.Load())
	}
	_ = rnA.Close()
	_ = rnB.Close()
}

func TestKeyedJobRunningAllowsOneQueuedFollowUpAndLatestPayload(t *testing.T) {
	rn, _, _ := newRunner(t)
	rn.now = time.Now
	rn.Poll = 10 * time.Millisecond
	var active, peak, runs atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	completed := make(chan string, 4)
	rn.Register(Kind{Name: "keyed", Concurrency: 2, Handler: func(_ context.Context, payload json.RawMessage) error {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		if runs.Add(1) == 1 {
			close(started)
			<-release
		}
		var msg string
		if err := json.Unmarshal(payload, &msg); err != nil {
			return err
		}
		completed <- msg
		active.Add(-1)
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		rn.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()
	if _, err := rn.Enqueue(ctx, "keyed", "k", "first", time.Time{}); err != nil {
		t.Fatal(err)
	}
	<-started
	// While the first copy runs, one queued follow-up is allowed.
	if _, err := rn.Enqueue(ctx, "keyed", "k", "second", time.Time{}); err != nil {
		t.Fatalf("follow-up enqueue: %v", err)
	}
	// A third trigger collapses into that queued follow-up and updates its payload.
	if _, err := rn.Enqueue(ctx, "keyed", "k", "third", time.Time{}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("third trigger: %v", err)
	}
	close(release)
	var got []string
	for range 2 {
		select {
		case v := <-completed:
			got = append(got, v)
		case <-time.After(5 * time.Second):
			t.Fatalf("timed out waiting for completions: %v", got)
		}
	}
	if len(got) != 2 || got[0] != "first" || got[1] != "third" {
		t.Fatalf("completed payloads = %v, want [first third]", got)
	}
	if runs.Load() != 2 || peak.Load() != 1 {
		t.Fatalf("runs=%d peak=%d, want 2 and 1", runs.Load(), peak.Load())
	}
}

func TestEnqueueExclusiveRejectsRunningKey(t *testing.T) {
	rn, _, _ := newRunner(t)
	rn.now = time.Now
	started := make(chan struct{})
	release := make(chan struct{})
	rn.Register(Kind{Name: "exclusive-key", Handler: func(context.Context, json.RawMessage) error {
		close(started)
		<-release
		return nil
	}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		rn.Run(ctx)
		close(done)
	}()
	defer func() {
		close(release)
		cancel()
		<-done
	}()
	if _, err := rn.EnqueueExclusive(ctx, "exclusive-key", "k", nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := rn.EnqueueExclusive(ctx, "exclusive-key", "k", nil, time.Time{}); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("exclusive enqueue while running: %v", err)
	}
}

func TestEnqueueRetriesInsertWhenQueuedCopyClaimedDuringConflict(t *testing.T) {
	rn, d, _ := newRunner(t)
	rn.Register(Kind{Name: "coal"})
	ctx := context.Background()
	first, err := rn.Enqueue(ctx, "coal", "k", map[string]string{"v": "one"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	rn.afterConflict = func() {
		rn.afterConflict = nil
		res, err := d.W.ExecContext(ctx, `UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?, runner = 'other' WHERE id = ?`,
			rn.now().Add(time.Hour).UnixMilli(), first)
		if err != nil {
			t.Errorf("simulate claim: %v", err)
			return
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Errorf("simulated claim affected %d rows", n)
		}
	}
	second, err := rn.Enqueue(ctx, "coal", "k", map[string]string{"v": "two"}, time.Time{})
	if err != nil || second == 0 || second == first {
		t.Fatalf("retry enqueue = %d, %v; want a new queued follow-up after the claim", second, err)
	}
	var state1, state2, payload1, payload2 string
	if err := d.R.QueryRow(`SELECT state, payload FROM jobs WHERE id = ?`, first).Scan(&state1, &payload1); err != nil {
		t.Fatal(err)
	}
	if err := d.R.QueryRow(`SELECT state, payload FROM jobs WHERE id = ?`, second).Scan(&state2, &payload2); err != nil {
		t.Fatal(err)
	}
	if state1 != "running" || state2 != "queued" || payload1 != `{"v":"one"}` || payload2 != `{"v":"two"}` {
		t.Fatalf("rows: %s %s / %s %s", state1, payload1, state2, payload2)
	}
}

func TestRecoverOrphansKeepsLockFileOnDBError(t *testing.T) {
	rn, d, now := newRunner(t)
	rn.LockDir = t.TempDir()
	ctx := context.Background()
	const old = "0123456789abcdef0123456789abcdef"
	lockPath := filepath.Join(rn.LockDir, ".jobs-"+old+".lock")
	if err := os.WriteFile(lockPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	rn.Register(Kind{Name: "once"})
	id, err := rn.Enqueue(ctx, "once", "", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?, runner = ? WHERE id = ?`,
		now.Add(10*time.Minute).UnixMilli(), old, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`CREATE TRIGGER fail_running_update BEFORE UPDATE ON jobs WHEN OLD.state = 'running'
		BEGIN SELECT RAISE(ABORT, 'simulated database error'); END`); err != nil {
		t.Fatal(err)
	}
	if err := rn.recoverOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("orphan lock file removed despite DB error: %v", err)
	}
}

func TestClaimQueryUsesKeyStateIndex(t *testing.T) {
	rn, _, _ := newRunner(t)
	rows, err := rn.r.Query(`EXPLAIN QUERY PLAN
		UPDATE jobs SET state = 'running', attempts = attempts + 1, lease_until = ?, runner = ?
		WHERE id = (
			SELECT q.id FROM jobs q
			WHERE q.kind = ? AND q.run_after <= ?
				AND (q.state = 'queued' OR (q.state = 'running' AND q.lease_until < ?))
				AND (q.key IS NULL OR NOT EXISTS (
					SELECT 1 FROM jobs running
					WHERE running.kind = q.kind AND running.key = q.key AND running.state = 'running' AND running.id <> q.id
				))
			ORDER BY q.run_after, q.id LIMIT 1
		)
		RETURNING id, payload`, 1, "n", "k", 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(plan, "\n")
	t.Logf("query plan:\n%s", joined)
	if !strings.Contains(joined, "jobs_key_state") {
		t.Fatalf("claim query plan does not use jobs_key_state:\n%s", joined)
	}
}

func TestGracefulShutdownDoesNotConsumeAttempt(t *testing.T) {
	rn, d, now := newRunner(t)
	ctx := context.Background()
	started := make(chan struct{})
	rn.Register(Kind{Name: "one", MaxAttempts: 1, Handler: func(jctx context.Context, _ json.RawMessage) error {
		close(started)
		<-jctx.Done()
		return jctx.Err()
	}})
	rn.Poll = 5 * time.Millisecond
	id, err := rn.Enqueue(ctx, "one", "", nil, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { rn.Run(runCtx); close(done) }()
	<-started
	cancel()
	<-done
	if j, _ := rn.Get(ctx, id); j.State != "queued" || j.Attempts != 0 {
		t.Fatalf("job after graceful shutdown: %+v", j)
	}
	var runs atomic.Int32
	rn.Register(Kind{Name: "one", MaxAttempts: 1, Handler: func(context.Context, json.RawMessage) error {
		runs.Add(1)
		return nil
	}})
	if err := d.W.QueryRow(`SELECT 1`).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if runs.Load() != 1 {
		t.Fatalf("single-attempt job ran %d times after restart, want 1", runs.Load())
	}
	if j, _ := rn.Get(ctx, id); j.State != "done" || j.Attempts != 1 {
		t.Fatalf("job after restart: %+v", j)
	}
}

func TestOrphanCrashHookCanQuarantine(t *testing.T) {
	rn, d, now := newRunner(t)
	rn.LockDir = t.TempDir()
	ctx := context.Background()
	const old = "0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(rn.LockDir, ".jobs-"+old+".lock"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	rn.Register(Kind{Name: "analyze", MaxAttempts: 2, Handler: func(context.Context, json.RawMessage) error { return nil }})
	id, err := rn.Enqueue(ctx, "analyze", "analyze:s_1", map[string]string{"site_id": "s_1"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`UPDATE jobs SET state = 'running', attempts = 1, lease_until = ?, runner = ? WHERE id = ?`,
		now.Add(time.Minute).UnixMilli(), old, id); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	rn.OnCrash = func(_ context.Context, kind string, payload []byte) (bool, error) {
		calls.Add(1)
		if kind != "analyze" || !strings.Contains(string(payload), "s_1") {
			t.Fatalf("crash hook: %s %s", kind, payload)
		}
		return true, nil
	}
	if err := rn.recoverOrphans(ctx); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("crash hook calls: %d", calls.Load())
	}
	if j, _ := rn.Get(ctx, id); j.State != "failed" || j.LastError != "job.quarantined" || j.Attempts != 1 {
		t.Fatalf("quarantined job: %+v", j)
	}
	if _, err := os.Stat(filepath.Join(rn.LockDir, ".jobs-"+old+".lock")); !os.IsNotExist(err) {
		t.Fatalf("dead owner lock kept: %v", err)
	}
}

func TestSuccessHookRunsOnlyWhenJobSucceeds(t *testing.T) {
	rn, _, _ := newRunner(t)
	ctx := context.Background()
	rn.Register(Kind{Name: "analyze", MaxAttempts: 2, Handler: func(context.Context, json.RawMessage) error { return nil }})
	rn.Register(Kind{Name: "optimize", MaxAttempts: 1, Handler: func(context.Context, json.RawMessage) error { return errors.New("boom") }})
	var gotKind string
	var gotPayload []byte
	rn.OnSuccess = func(_ context.Context, kind string, payload []byte) {
		gotKind = kind
		gotPayload = append([]byte(nil), payload...)
	}
	id, err := rn.Enqueue(ctx, "analyze", "analyze:s_1", map[string]string{"site_id": "s_1"}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if j, _ := rn.Get(ctx, id); j.State != "done" {
		t.Fatalf("job state: %+v", j)
	}
	if gotKind != "analyze" || !strings.Contains(string(gotPayload), "s_1") {
		t.Fatalf("success hook: kind=%q payload=%s", gotKind, gotPayload)
	}
	gotKind = ""
	if _, err := rn.Enqueue(ctx, "optimize", "optimize:s_2", map[string]string{"site_id": "s_2"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := rn.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if gotKind != "" {
		t.Fatalf("success hook called for failed job: %q", gotKind)
	}
}
