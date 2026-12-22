package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
)

const (
	// ControlLeaseKey holds the activity lease of a running control process. The lock on
	// control/tmp is the primary guard; this lease is a second signal in the database for
	// administrators and tools that cannot rely on the file lock.
	ControlLeaseKey = "control_active_lease"
	// ControlLeaseEvery is how often control refreshes the lease.
	ControlLeaseEvery = 30 * time.Second
	// ControlLeaseStaleAfter is when a missing heartbeat marks the lease as stale.
	ControlLeaseStaleAfter = 3 * ControlLeaseEvery
)

// CheckControlLease reports whether the database has a fresh control activity lease. A
// missing database or row is not an error and counts as inactive.
func CheckControlLease(ctx context.Context, dbPath string, now time.Time) (active bool, last time.Time, err error) {
	_, updatedAt, ok, err := db.ReadSettingWithTime(ctx, dbPath, ControlLeaseKey)
	if err != nil || !ok || updatedAt <= 0 {
		return false, time.Time{}, err
	}
	last = time.UnixMilli(updatedAt)
	age := now.Sub(last)
	// A heartbeat in the future means the clock moved backwards; treat it as stale instead
	// of keeping the lock alive indefinitely.
	if age < 0 || age >= ControlLeaseStaleAfter {
		return false, last, nil
	}
	return true, last, nil
}

// ControlLeaseRemaining is how long until the lease of last is stale at now.
func ControlLeaseRemaining(last, now time.Time) time.Duration {
	d := ControlLeaseStaleAfter - now.Sub(last)
	if d < 0 {
		return 0
	}
	return d
}

func newControlLeaseToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("%x-%d", time.Now().UnixNano(), randIntFallback())
}

func randIntFallback() int64 { return time.Now().UnixNano() & 0xffffff }

func (s *Server) writeControlLease(ctx context.Context, token string) error {
	_, err := s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		ControlLeaseKey, token, s.nowTime().UnixMilli())
	return err
}

func (s *Server) clearControlLease(ctx context.Context, token string) error {
	_, err := s.db.W.ExecContext(ctx, `DELETE FROM settings WHERE key = ? AND value = ?`, ControlLeaseKey, token)
	return err
}

// runControlLease refreshes the activity lease while ctx is live. Writes happen on a separate
// goroutine so the health gate and trial path are never delayed by the heartbeat.
func (s *Server) runControlLease(ctx context.Context, token string) {
	every := s.leaseEvery
	if every <= 0 {
		every = ControlLeaseEvery
	}
	write := func() {
		wctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.writeControlLease(wctx, token); err != nil && s.log != nil {
			s.log.Warn("control activity lease could not be written", "error", err)
		}
	}
	write()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			write()
		}
	}
}

// startControlLease starts the heartbeat and returns a stop function that also clears the
// lease if this process still owns it.
func (s *Server) startControlLease() (stop func()) {
	token := newControlLeaseToken()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runControlLease(ctx, token)
	}()
	return func() {
		cancel()
		<-done
		clearCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := s.clearControlLease(clearCtx, token); err != nil && s.log != nil {
			s.log.Warn("control activity lease could not be cleared", "error", err)
		}
	}
}
