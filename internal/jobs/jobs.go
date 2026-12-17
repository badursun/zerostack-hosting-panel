// Package jobs is a small durable job queue in SQLite with leases, retries and per-kind
// concurrency, plus a scheduler for recurring work. A crash mid-job is recovered when the
// lease expires; jobs with a key are deduplicated while queued or running.
package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Handler runs one job. Returning an error schedules a retry (with backoff) until the job's
// attempts are exhausted; wrap it with Permanent to fail immediately.
type Handler func(ctx context.Context, payload json.RawMessage) error

type permanent struct{ error }

// Permanent marks an error as not worth retrying.
func Permanent(err error) error { return permanent{err} }

// Kind configures a job type.
type Kind struct {
	Name        string
	Handler     Handler
	Concurrency int           // default 1
	Lease       time.Duration // default 5 min; renewed while running
	MaxAttempts int           // default 5
}

// Job is a queued unit of work as stored.
type Job struct {
	ID        int64
	Kind      string
	Key       string
	State     string
	Attempts  int
	LastError string
}

// Runner executes jobs.
type Runner struct {
	w, r    *sql.DB
	log     *slog.Logger
	kinds   map[string]*Kind
	running map[string]int
	mu      sync.Mutex
	wake    chan struct{}
	now     func() time.Time
	Poll    time.Duration
	wg      sync.WaitGroup
}

// NewRunner creates a runner. Register kinds before Run.
func NewRunner(w, r *sql.DB, log *slog.Logger) *Runner {
	return &Runner{w: w, r: r, log: log, kinds: map[string]*Kind{}, running: map[string]int{},
		wake: make(chan struct{}, 1), now: time.Now, Poll: 2 * time.Second}
}

// Register adds a job kind.
func (rn *Runner) Register(k Kind) {
	if k.Concurrency <= 0 {
		k.Concurrency = 1
	}
	if k.Lease <= 0 {
		k.Lease = 5 * time.Minute
	}
	if k.MaxAttempts <= 0 {
		k.MaxAttempts = 5
	}
	rn.kinds[k.Name] = &k
}

// ErrDuplicate is returned by Enqueue when a job with the same kind and key is pending.
var ErrDuplicate = errors.New("job already queued or running")

// Enqueue adds a job. key may be empty; a non-empty key is unique among pending jobs.
func (rn *Runner) Enqueue(ctx context.Context, kind, key string, payload any, runAfter time.Time) (int64, error) {
	k, ok := rn.kinds[kind]
	if !ok {
		return 0, fmt.Errorf("unknown job kind %q", kind)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	if runAfter.IsZero() {
		runAfter = rn.now()
	}
	var keyArg any
	if key != "" {
		keyArg = key
	}
	res, err := rn.w.ExecContext(ctx, `INSERT INTO jobs (kind, key, payload, state, max_attempts, run_after, created_at)
		VALUES (?, ?, ?, 'queued', ?, ?, ?)`, kind, keyArg, string(b), k.MaxAttempts, runAfter.UnixMilli(), rn.now().UnixMilli())
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return 0, ErrDuplicate
		}
		return 0, err
	}
	select {
	case rn.wake <- struct{}{}:
	default:
	}
	return res.LastInsertId()
}

// Get returns a job by ID.
func (rn *Runner) Get(ctx context.Context, id int64) (Job, error) {
	var j Job
	var key sql.NullString
	err := rn.r.QueryRowContext(ctx, `SELECT id, kind, key, state, attempts, last_error FROM jobs WHERE id = ?`, id).
		Scan(&j.ID, &j.Kind, &key, &j.State, &j.Attempts, &j.LastError)
	j.Key = key.String
	return j, err
}

// claim takes the next ready job of a kind with free capacity.
func (rn *Runner) claim(ctx context.Context) (*Kind, int64, json.RawMessage, error) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	now := rn.now().UnixMilli()
	for name, k := range rn.kinds {
		if rn.running[name] >= k.Concurrency {
			continue
		}
		var id int64
		var payload string
		err := rn.w.QueryRowContext(ctx, `UPDATE jobs SET state = 'running', attempts = attempts + 1, lease_until = ?
			WHERE id = (SELECT id FROM jobs WHERE kind = ? AND run_after <= ? AND
				(state = 'queued' OR (state = 'running' AND lease_until < ?)) ORDER BY run_after, id LIMIT 1)
			RETURNING id, payload`, now+k.Lease.Milliseconds(), name, now, now).Scan(&id, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, 0, nil, err
		}
		rn.running[name]++
		return k, id, json.RawMessage(payload), nil
	}
	return nil, 0, nil, nil
}

func backoff(attempt int) time.Duration {
	d := 30 * time.Second << min(attempt-1, 8)
	return min(d, 2*time.Hour)
}

func (rn *Runner) execute(ctx context.Context, k *Kind, id int64, payload json.RawMessage) {
	defer func() {
		rn.mu.Lock()
		rn.running[k.Name]--
		rn.mu.Unlock()
		select {
		case rn.wake <- struct{}{}:
		default:
		}
	}()
	jctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Renew the lease while the handler runs.
	go func() {
		t := time.NewTicker(k.Lease / 3)
		defer t.Stop()
		for {
			select {
			case <-jctx.Done():
				return
			case <-t.C:
				rn.w.ExecContext(context.WithoutCancel(jctx), `UPDATE jobs SET lease_until = ? WHERE id = ? AND state = 'running'`,
					rn.now().Add(k.Lease).UnixMilli(), id)
			}
		}
	}()
	err := func() (err error) {
		defer func() {
			if p := recover(); p != nil {
				err = fmt.Errorf("panic: %v", p)
			}
		}()
		return k.Handler(jctx, payload)
	}()
	cancel()
	bg := context.WithoutCancel(ctx)
	if err == nil {
		rn.w.ExecContext(bg, `UPDATE jobs SET state = 'done', lease_until = NULL, last_error = '', finished_at = ? WHERE id = ?`, rn.now().UnixMilli(), id)
		return
	}
	if ctx.Err() != nil {
		// Shutting down: leave the job for the next start (its lease will expire).
		return
	}
	var attempts, maxAttempts int
	rn.r.QueryRowContext(bg, `SELECT attempts, max_attempts FROM jobs WHERE id = ?`, id).Scan(&attempts, &maxAttempts)
	msg := err.Error()
	if len(msg) > 500 {
		msg = msg[:500]
	}
	var perm permanent
	if errors.As(err, &perm) || attempts >= maxAttempts {
		rn.log.Error("job failed", "kind", k.Name, "id", id, "attempts", attempts, "error", msg)
		rn.w.ExecContext(bg, `UPDATE jobs SET state = 'failed', lease_until = NULL, last_error = ?, finished_at = ? WHERE id = ?`, msg, rn.now().UnixMilli(), id)
		return
	}
	rn.log.Warn("job will be retried", "kind", k.Name, "id", id, "attempt", attempts, "error", msg)
	rn.w.ExecContext(bg, `UPDATE jobs SET state = 'queued', lease_until = NULL, last_error = ?, run_after = ? WHERE id = ?`,
		msg, rn.now().Add(backoff(attempts)).UnixMilli(), id)
}

// RunOnce claims and runs ready jobs until none is left (used by tests and at startup).
func (rn *Runner) RunOnce(ctx context.Context) error {
	for {
		k, id, payload, err := rn.claim(ctx)
		if err != nil || k == nil {
			return err
		}
		rn.execute(ctx, k, id, payload)
	}
}

// Run processes jobs until ctx is cancelled, then waits for running handlers.
func (rn *Runner) Run(ctx context.Context) {
	t := time.NewTicker(rn.Poll)
	defer t.Stop()
	for {
		for {
			k, id, payload, err := rn.claim(ctx)
			if err != nil {
				if ctx.Err() == nil {
					rn.log.Error("job claim failed", "error", err)
				}
				break
			}
			if k == nil {
				break
			}
			rn.wg.Add(1)
			go func() {
				defer rn.wg.Done()
				rn.execute(ctx, k, id, payload)
			}()
		}
		select {
		case <-ctx.Done():
			rn.wg.Wait()
			return
		case <-t.C:
		case <-rn.wake:
		}
	}
}

// Prune deletes finished jobs older than age.
func (rn *Runner) Prune(ctx context.Context, age time.Duration) (int64, error) {
	res, err := rn.w.ExecContext(ctx, `DELETE FROM jobs WHERE state IN ('done', 'failed') AND finished_at < ?`, rn.now().Add(-age).UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
