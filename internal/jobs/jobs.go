// Package jobs is a small durable job queue in SQLite with leases, retries and per-kind
// concurrency, plus a scheduler for recurring work. A crash mid-job is recovered when the
// lease expires; jobs with a key are deduplicated while queued or running.
package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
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
	// afterConflict is a test hook called after an INSERT hits the queued-key constraint and
	// before the queued payload update. Nil in production.
	afterConflict func()

	// OnCrash, when set, is called for a running job left behind by a process that is gone
	// (an unclean exit). Returning quarantine=true fails the job as quarantined instead of
	// retrying it. A nil hook keeps the normal retry behavior.
	OnCrash func(ctx context.Context, kind string, payload []byte) (quarantine bool, err error)

	// OnSuccess, when set, is called after a job finishes without error.
	OnSuccess func(ctx context.Context, kind string, payload []byte)

	// LockDir holds one lock file per live runner (when set), so a new control process can
	// tell that a job's previous owner is gone instead of waiting out its lease. The runner's
	// start nonce is stored with each claimed job.
	LockDir  string
	nonce    string
	lockMu   sync.Mutex
	lockFile *os.File
	lockPath string
}

var runnerNonceRe = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

func newRunnerNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	return fmt.Sprintf("%016x%016x", uint64(os.Getpid()), uint64(time.Now().UnixNano()))
}

// NewRunner creates a runner. Register kinds before Run.
func NewRunner(w, r *sql.DB, log *slog.Logger) *Runner {
	return &Runner{w: w, r: r, log: log, kinds: map[string]*Kind{}, running: map[string]int{},
		wake: make(chan struct{}, 1), now: time.Now, Poll: 2 * time.Second, nonce: newRunnerNonce()}
}

// ensureRunnerLock takes the runner's own lock file once, so other processes can tell that
// this process is still alive. Without LockDir (some tests) leases still work as before.
func (rn *Runner) ensureRunnerLock() error {
	rn.lockMu.Lock()
	defer rn.lockMu.Unlock()
	if rn.lockFile != nil || rn.LockDir == "" || !lockFilesSupported {
		return nil
	}
	if err := os.MkdirAll(rn.LockDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(rn.LockDir, ".jobs-"+rn.nonce+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	ok, err := tryFlock(f)
	if err == nil && !ok {
		err = errors.New("runner lock already held")
	}
	if err != nil {
		f.Close()
		return err
	}
	_ = f.Truncate(0)
	_, _ = f.WriteString(fmt.Sprintf("%d\n", os.Getpid()))
	rn.lockFile, rn.lockPath = f, path
	return nil
}

// Close releases this runner's lock file. Jobs already requeued by shutdown are not affected.
func (rn *Runner) Close() error {
	rn.lockMu.Lock()
	defer rn.lockMu.Unlock()
	var err error
	if rn.lockFile != nil {
		err = errors.Join(unlockFlock(rn.lockFile), rn.lockFile.Close())
		if rmErr := os.Remove(rn.lockPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			err = errors.Join(err, rmErr)
		}
		rn.lockFile, rn.lockPath = nil, ""
	}
	return err
}

// recoverOrphans immediately requeues jobs left running by a previous process whose lock file
// is no longer held. A lock that is still held (the old process is alive, for example during
// an update overlap) is left alone, so the same job is never run twice; jobs with no owner
// column value from older versions keep the lease-expiry behaviour.
func (rn *Runner) recoverOrphans(ctx context.Context) error {
	if !lockFilesSupported || rn.LockDir == "" {
		return nil
	}
	rows, err := rn.r.QueryContext(ctx, `SELECT DISTINCT runner FROM jobs
		WHERE state = 'running' AND runner <> '' AND runner <> ?`, rn.nonce)
	if err != nil {
		return err
	}
	var owners []string
	for rows.Next() {
		var owner string
		if err := rows.Scan(&owner); err != nil {
			rows.Close()
			return err
		}
		if runnerNonceRe.MatchString(owner) {
			owners = append(owners, owner)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	var recovered int64
	for _, owner := range owners {
		path := filepath.Join(rn.LockDir, ".jobs-"+owner+".lock")
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue // cannot prove the owner is gone; let the lease expire
		}
		if err != nil {
			continue
		}
		ok, lerr := tryFlock(f)
		if lerr == nil && ok {
			_ = unlockFlock(f)
			_ = f.Close()
			ids, qerr := rn.runningJobs(ctx, owner)
			if qerr != nil {
				return qerr
			}
			handledAll := true
			now := rn.now().UnixMilli()
			for _, job := range ids {
				quarantined := false
				if rn.OnCrash != nil {
					q, cerr := rn.OnCrash(ctx, job.kind, []byte(job.payload))
					if cerr != nil {
						handledAll = false
						continue
					}
					quarantined = q
				}
				if quarantined || job.attempts >= job.maxAttempts {
					code := "max attempts reached"
					if quarantined {
						code = "job.quarantined"
					}
					res, uerr := rn.w.ExecContext(ctx, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '',
						last_error = CASE WHEN ? = 'job.quarantined' OR last_error = '' THEN ? ELSE last_error END, finished_at = ?
						WHERE id = ? AND state = 'running' AND runner = ?`, code, code, now, job.id, owner)
					if uerr != nil {
						handledAll = false
						continue
					}
					if n, _ := res.RowsAffected(); n > 0 {
						recovered += n
					}
					continue
				}
				runAfter := rn.now().Add(backoff(max(job.attempts, 1))).UnixMilli()
				res, uerr := rn.w.ExecContext(ctx, `UPDATE jobs SET state = 'queued', lease_until = NULL, runner = '', run_after = ?
					WHERE id = ? AND state = 'running' AND runner = ?`, runAfter, job.id, owner)
				if uniqueConflict(uerr) {
					if _, ferr := rn.w.ExecContext(ctx, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '', last_error = ?, finished_at = ?
						WHERE id = ? AND state = 'running' AND runner = ?`, "superseded by a queued job", now, job.id, owner); ferr != nil {
						handledAll = false
					}
					continue
				}
				if uerr != nil {
					handledAll = false
					continue
				}
				if n, _ := res.RowsAffected(); n > 0 {
					recovered += n
				}
			}
			if handledAll {
				_ = os.Remove(path)
			}
		} else {
			_ = f.Close()
		}
	}
	// Stale lock files without running jobs are safe to remove when their lock is free.
	if entries, err := os.ReadDir(rn.LockDir); err == nil {
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, ".jobs-") || !strings.HasSuffix(name, ".lock") {
				continue
			}
			owner := strings.TrimSuffix(strings.TrimPrefix(name, ".jobs-"), ".lock")
			if owner == rn.nonce || !runnerNonceRe.MatchString(owner) {
				continue
			}
			path := filepath.Join(rn.LockDir, name)
			var running int
			if err := rn.r.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE state = 'running' AND runner = ?`, owner).Scan(&running); err != nil || running > 0 {
				continue
			}
			if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				if ok, lerr := tryFlock(f); lerr == nil && ok {
					_ = unlockFlock(f)
					_ = os.Remove(path)
				}
				_ = f.Close()
			}
		}
	}
	if recovered > 0 && rn.log != nil {
		rn.log.Warn("recovered jobs left running by a previous process", "count", recovered)
	}
	return nil
}

type runningJob struct {
	id                    int64
	kind                  string
	payload               string
	attempts, maxAttempts int
}

func (rn *Runner) runningJobs(ctx context.Context, owner string) ([]runningJob, error) {
	rows, err := rn.r.QueryContext(ctx, `SELECT id, kind, payload, attempts, max_attempts FROM jobs WHERE state = 'running' AND runner = ? ORDER BY id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []runningJob
	for rows.Next() {
		var job runningJob
		if err := rows.Scan(&job.id, &job.kind, &job.payload, &job.attempts, &job.maxAttempts); err != nil {
			return nil, err
		}
		out = append(out, job)
	}
	return out, rows.Err()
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

// ErrDuplicate is returned by Enqueue when a job with the same kind and key is already queued.
// The queued copy's payload is updated to the latest call's payload before returning.
var ErrDuplicate = errors.New("job already queued")

func uniqueConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE")
}

// Enqueue adds a job. key may be empty; a non-empty key may exist once as queued while one copy
// is running. A duplicate queued request keeps the newest payload and run time.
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
	for attempt := 0; attempt < 100; attempt++ {
		res, err := rn.w.ExecContext(ctx, `INSERT INTO jobs (kind, key, payload, state, max_attempts, run_after, created_at)
			VALUES (?, ?, ?, 'queued', ?, ?, ?)`, kind, keyArg, string(b), k.MaxAttempts, runAfter.UnixMilli(), rn.now().UnixMilli())
		if err == nil {
			select {
			case rn.wake <- struct{}{}:
			default:
			}
			return res.LastInsertId()
		}
		if !uniqueConflict(err) || key == "" {
			return 0, err
		}
		if rn.afterConflict != nil {
			rn.afterConflict()
		}
		ures, uerr := rn.w.ExecContext(ctx, `UPDATE jobs SET payload = ?, max_attempts = ?, run_after = ?
			WHERE kind = ? AND key = ? AND state = 'queued'`, string(b), k.MaxAttempts, runAfter.UnixMilli(), kind, key)
		if uerr != nil {
			return 0, uerr
		}
		if n, _ := ures.RowsAffected(); n > 0 {
			select {
			case rn.wake <- struct{}{}:
			default:
			}
			return 0, ErrDuplicate
		}
		// The queued copy was claimed between the insert conflict and this update; retry the
		// insert so the latest trigger becomes the single queued follow-up.
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	return 0, errors.New("could not enqueue job")
}

// Active reports whether a job of kind with key is queued or running.
func (rn *Runner) Active(ctx context.Context, kind, key string) (bool, error) {
	var n int
	err := rn.r.QueryRowContext(ctx, `SELECT count(*) FROM jobs WHERE kind = ? AND key = ? AND state IN ('queued', 'running')`, kind, key).Scan(&n)
	return n > 0, err
}

// EnqueueExclusive adds a job unless one with the same kind and key is already queued or
// running. Callers that treat a duplicate request as busy/conflict use this instead of the
// coalescing Enqueue, which allows one queued follow-up behind a running copy.
func (rn *Runner) EnqueueExclusive(ctx context.Context, kind, key string, payload any, runAfter time.Time) (int64, error) {
	if key != "" {
		rn.mu.Lock()
		active, err := rn.Active(ctx, kind, key)
		if err != nil {
			rn.mu.Unlock()
			return 0, err
		}
		if active {
			rn.mu.Unlock()
			return 0, ErrDuplicate
		}
		id, err := rn.Enqueue(ctx, kind, key, payload, runAfter)
		rn.mu.Unlock()
		return id, err
	}
	return rn.Enqueue(ctx, kind, key, payload, runAfter)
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
	if _, err := rn.w.ExecContext(ctx, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '',
		last_error = CASE WHEN last_error = '' THEN ? ELSE last_error END, finished_at = ?
		WHERE attempts >= max_attempts AND (state = 'queued' OR (state = 'running' AND lease_until IS NOT NULL AND lease_until < ?))`,
		"max attempts reached", now, now); err != nil {
		return nil, 0, nil, err
	}
	for name, k := range rn.kinds {
		if rn.running[name] >= k.Concurrency {
			continue
		}
		var id int64
		var payload string
		err := rn.w.QueryRowContext(ctx, `UPDATE jobs SET state = 'running', attempts = attempts + 1, lease_until = ?, runner = ?
			WHERE id = (
				SELECT q.id FROM jobs q
				WHERE q.kind = ? AND q.run_after <= ? AND q.attempts < q.max_attempts
					AND (q.state = 'queued' OR (q.state = 'running' AND q.lease_until < ?))
					AND (q.key IS NULL OR NOT EXISTS (
						SELECT 1 FROM jobs running
						WHERE running.kind = q.kind AND running.key = q.key AND running.state = 'running' AND running.id <> q.id
					))
				ORDER BY q.run_after, q.id LIMIT 1
			)
			RETURNING id, payload`, now+k.Lease.Milliseconds(), rn.nonce, name, now, now).Scan(&id, &payload)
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
				rn.w.ExecContext(context.WithoutCancel(jctx), `UPDATE jobs SET lease_until = ? WHERE id = ? AND state = 'running' AND runner = ?`,
					rn.now().Add(k.Lease).UnixMilli(), id, rn.nonce)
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
		rn.w.ExecContext(bg, `UPDATE jobs SET state = 'done', lease_until = NULL, runner = '', last_error = '', finished_at = ? WHERE id = ? AND runner = ?`,
			rn.now().UnixMilli(), id, rn.nonce)
		if rn.OnSuccess != nil {
			rn.OnSuccess(bg, k.Name, payload)
		}
		return
	}
	if ctx.Err() != nil {
		// Shutting down gracefully: put the job back for the next process at once. If another
		// queued copy of the same key exists, that copy will handle the pending work; retire
		// this one instead of leaving it running. Other failures leave it to lease recovery.
		// Shutdown is not an attempt: a single-attempt job (minify, images, load test) must
		// still be runnable by the next process instead of being retired as exhausted.
		_, uerr := rn.w.ExecContext(bg, `UPDATE jobs SET state = 'queued', lease_until = NULL, runner = '',
			attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END, run_after = ?
			WHERE id = ? AND state = 'running' AND runner = ?`, rn.now().UnixMilli(), id, rn.nonce)
		if uniqueConflict(uerr) {
			rn.w.ExecContext(bg, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '',
				attempts = CASE WHEN attempts > 0 THEN attempts - 1 ELSE 0 END, last_error = ?, finished_at = ?
				WHERE id = ? AND runner = ?`, "superseded by a queued job", rn.now().UnixMilli(), id, rn.nonce)
		}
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
		rn.w.ExecContext(bg, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '', last_error = ?, finished_at = ? WHERE id = ? AND runner = ?`,
			msg, rn.now().UnixMilli(), id, rn.nonce)
		return
	}
	rn.log.Warn("job will be retried", "kind", k.Name, "id", id, "attempt", attempts, "error", msg)
	_, uerr := rn.w.ExecContext(bg, `UPDATE jobs SET state = 'queued', lease_until = NULL, runner = '', last_error = ?, run_after = ? WHERE id = ? AND runner = ?`,
		msg, rn.now().Add(backoff(attempts)).UnixMilli(), id, rn.nonce)
	if uniqueConflict(uerr) {
		// A queued follow-up with the same key is already waiting for the latest state.
		rn.w.ExecContext(bg, `UPDATE jobs SET state = 'failed', lease_until = NULL, runner = '', last_error = ?, finished_at = ?
			WHERE id = ? AND runner = ?`, msg, rn.now().UnixMilli(), id, rn.nonce)
	}
}

// RunOnce claims and runs ready jobs until none is left (used by tests and at startup).
func (rn *Runner) RunOnce(ctx context.Context) error {
	if err := rn.ensureRunnerLock(); err != nil && rn.log != nil {
		rn.log.Warn("runner lock unavailable", "error", err)
	}
	if err := rn.recoverOrphans(ctx); err != nil && ctx.Err() == nil && rn.log != nil {
		rn.log.Warn("orphan job recovery failed", "error", err)
	}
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
	if err := rn.ensureRunnerLock(); err != nil && rn.log != nil {
		rn.log.Warn("runner lock unavailable", "error", err)
	}
	if err := rn.recoverOrphans(ctx); err != nil && ctx.Err() == nil && rn.log != nil {
		rn.log.Warn("orphan job recovery failed", "error", err)
	}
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
