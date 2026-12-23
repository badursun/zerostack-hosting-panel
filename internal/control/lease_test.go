package control

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
)

func TestControlLeaseFreshStaleAndOwnership(t *testing.T) {
	t.Parallel()
	if ControlLeaseEvery != 30*time.Second || ControlLeaseStaleAfter != 90*time.Second {
		t.Fatalf("lease timings: every=%s stale=%s", ControlLeaseEvery, ControlLeaseStaleAfter)
	}
	e := newEnv(t)
	fixed := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	e.s.now = func() time.Time { return fixed }
	ctx := context.Background()
	dbPath := DBPath(e.s.cfg.DataDir)

	active, last, err := CheckControlLease(ctx, dbPath, fixed)
	if err != nil || active || !last.IsZero() {
		t.Fatalf("without lease: active=%v last=%v err=%v", active, last, err)
	}
	const token = "lease-token"
	if err := e.s.writeControlLease(ctx, token); err != nil {
		t.Fatal(err)
	}
	active, last, err = CheckControlLease(ctx, dbPath, fixed)
	if err != nil || !active || !last.Equal(fixed) {
		t.Fatalf("fresh lease: active=%v last=%v err=%v", active, last, err)
	}
	active, _, err = CheckControlLease(ctx, dbPath, fixed.Add(ControlLeaseStaleAfter-time.Millisecond))
	if err != nil || !active {
		t.Fatalf("lease before stale limit: active=%v err=%v", active, err)
	}
	active, _, err = CheckControlLease(ctx, dbPath, fixed.Add(ControlLeaseStaleAfter))
	if err != nil || active {
		t.Fatalf("lease at stale limit: active=%v err=%v", active, err)
	}
	// A clock moved backwards must not keep a future-dated heartbeat alive forever.
	if err := e.s.writeControlLease(ctx, token); err != nil {
		t.Fatal(err)
	}
	if active, _, err := CheckControlLease(ctx, dbPath, fixed.Add(-time.Minute)); err != nil || active {
		t.Fatalf("future lease treated as active: active=%v err=%v", active, err)
	}
	e.s.now = func() time.Time { return fixed }
	// Another owner's token cannot clear this lease.
	if err := e.s.clearControlLease(ctx, "other-owner"); err != nil {
		t.Fatal(err)
	}
	if active, _, _ := CheckControlLease(ctx, dbPath, fixed); !active {
		t.Fatal("lease cleared by another owner")
	}
	if err := e.s.clearControlLease(ctx, token); err != nil {
		t.Fatal(err)
	}
	if active, _, _ := CheckControlLease(ctx, dbPath, fixed); active {
		t.Fatal("lease still present after owner clear")
	}
}

func TestDetectImageVersion(t *testing.T) {
	t.Setenv(launcher.ImageVersionEnv, "v0.1.0-rc.1")
	if got := detectImageVersion(t.TempDir()); got != "v0.1.0-rc.1" {
		t.Fatalf("image version from env: %q", got)
	}
	script := filepath.Join(t.TempDir(), "zerostack")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'zerostack v0.1.0-rc.2 (commit x, built y)'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := probeBinaryVersion(script); got != "v0.1.0-rc.2" {
		t.Fatalf("probed binary version: %q", got)
	}
	t.Setenv(launcher.ImageVersionEnv, "")
	if got := detectImageVersion(t.TempDir()); got != buildinfo.Version {
		t.Fatalf("embedded binary image version: %q, want %q", got, buildinfo.Version)
	}
}

func TestStartControlLeaseHeartbeatAndClear(t *testing.T) {
	e := newEnv(t)
	e.s.leaseEvery = 2 * time.Millisecond
	stop := e.s.startControlLease()
	stopped := false
	defer func() {
		if !stopped {
			stop()
		}
	}()
	ctx := context.Background()
	dbPath := DBPath(e.s.cfg.DataDir)
	var first int64
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, at, ok, err := db.ReadSettingWithTime(ctx, dbPath, ControlLeaseKey)
		if err != nil {
			t.Fatal(err)
		}
		if ok && at > 0 {
			first = at
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lease was not written")
		}
		time.Sleep(time.Millisecond)
	}
	deadline = time.Now().Add(3 * time.Second)
	for {
		_, at, ok, err := db.ReadSettingWithTime(ctx, dbPath, ControlLeaseKey)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatal("lease disappeared while control ran")
		}
		if at > first {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("lease heartbeat did not advance")
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	stopped = true
	active, _, err := CheckControlLease(ctx, dbPath, time.Now())
	if err != nil || active {
		t.Fatalf("lease after stop: active=%v err=%v", active, err)
	}
}
