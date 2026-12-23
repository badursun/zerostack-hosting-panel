package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func captureInstalledExec(t *testing.T) (*launcher.Decision, *[]string, *[]string, *int) {
	t.Helper()
	prev := execInstalled
	t.Cleanup(func() { execInstalled = prev })
	var gotD launcher.Decision
	var gotArgs, gotEnv []string
	calls := 0
	execInstalled = func(d launcher.Decision, args, env []string) error {
		calls++
		gotD, gotArgs, gotEnv = d, append([]string{}, args...), append([]string{}, env...)
		return nil
	}
	return &gotD, &gotArgs, &gotEnv, &calls
}

func envHas(env []string, want string) bool {
	for _, e := range env {
		if e == want {
			return true
		}
	}
	return false
}

func TestUseInstalledReleaseRedirectsToNewerHealthyRelease(t *testing.T) {
	dir := t.TempDir()
	inst := writeInstalled(t, dir, "v0.2.0")
	if err := (launcher.State{Healthy: &inst}).Save(dir); err != nil {
		t.Fatal(err)
	}
	oldVersion := buildinfo.Version
	buildinfo.Version = "v0.1.0"
	t.Cleanup(func() { buildinfo.Version = oldVersion })
	gotD, gotArgs, gotEnv, calls := captureInstalledExec(t)
	var errOut bytes.Buffer
	code, done := useInstalledRelease(&config.Config{DataDir: dir}, []string{"admin", "rollback", "--restore-database"}, &errOut)
	if code != 0 || !done || *calls != 1 {
		t.Fatalf("redirect: code=%d done=%v calls=%d stderr=%s", code, done, *calls, errOut.String())
	}
	if gotD.Version != "v0.2.0" || gotD.Exec != update.BinaryPath(launcher.Releases(dir), "v0.2.0") {
		t.Fatalf("decision: %+v", gotD)
	}
	if len(*gotArgs) != 4 || (*gotArgs)[1] != "admin" || (*gotArgs)[2] != "rollback" || (*gotArgs)[3] != "--restore-database" {
		t.Fatalf("exec args: %v", *gotArgs)
	}
	if !envHas(*gotEnv, launcher.ImageVersionEnv+"=v0.1.0") {
		t.Fatalf("image version missing from env: %v", *gotEnv)
	}
	if !strings.Contains(errOut.String(), "using installed release v0.2.0") {
		t.Fatalf("redirect notice: %q", errOut.String())
	}
}

func TestUseInstalledReleaseRejectsTamperedBinary(t *testing.T) {
	dir := t.TempDir()
	inst := writeInstalled(t, dir, "v0.2.0")
	path := update.BinaryPath(launcher.Releases(dir), "v0.2.0")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho tampered\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (launcher.State{Healthy: &inst}).Save(dir); err != nil {
		t.Fatal(err)
	}
	oldVersion := buildinfo.Version
	buildinfo.Version = "v0.1.0"
	t.Cleanup(func() { buildinfo.Version = oldVersion })
	_, _, _, calls := captureInstalledExec(t)
	var errOut bytes.Buffer
	if code, done := useInstalledRelease(&config.Config{DataDir: dir}, []string{"admin", "create"}, &errOut); code != 0 || done || *calls != 0 {
		t.Fatalf("tampered release used: code=%d done=%v calls=%d", code, done, *calls)
	}
}

func TestUseInstalledReleaseStopsWhenExecFails(t *testing.T) {
	dir := t.TempDir()
	inst := writeInstalled(t, dir, "v0.2.0")
	if err := (launcher.State{Healthy: &inst}).Save(dir); err != nil {
		t.Fatal(err)
	}
	oldVersion := buildinfo.Version
	buildinfo.Version = "v0.1.0"
	t.Cleanup(func() { buildinfo.Version = oldVersion })
	prev := execInstalled
	t.Cleanup(func() { execInstalled = prev })
	execInstalled = func(launcher.Decision, []string, []string) error { return errors.New("exec refused") }
	var errOut bytes.Buffer
	code, done := useInstalledRelease(&config.Config{DataDir: dir}, []string{"admin", "rollback"}, &errOut)
	if code != 1 || !done || !strings.Contains(errOut.String(), "cannot start installed release v0.2.0") {
		t.Fatalf("failed exec: code=%d done=%v stderr=%q", code, done, errOut.String())
	}
}

func TestAdminAndRestoreCommandsUseInstalledRelease(t *testing.T) {
	dir := t.TempDir()
	inst := writeInstalled(t, dir, "v0.2.0")
	if err := (launcher.State{Healthy: &inst}).Save(dir); err != nil {
		t.Fatal(err)
	}
	oldVersion := buildinfo.Version
	buildinfo.Version = "v0.1.0"
	t.Cleanup(func() { buildinfo.Version = oldVersion })
	for _, tc := range []struct {
		name string
		args []string
		env  map[string]string
	}{
		{"admin create", []string{"admin", "create"}, map[string]string{"ZEROSTACK_DATA_DIR": dir}},
		{"admin reset-password", []string{"admin", "reset-password"}, map[string]string{"ZEROSTACK_DATA_DIR": dir}},
		{"admin disable-2fa", []string{"admin", "disable-2fa"}, map[string]string{"ZEROSTACK_DATA_DIR": dir}},
		{"admin rollback", []string{"admin", "rollback"}, map[string]string{"ZEROSTACK_DATA_DIR": dir}},
		{"admin remove-routes", []string{"admin", "remove-routes"}, map[string]string{"ZEROSTACK_DATA_DIR": dir}},
		{"admin key-id", []string{"admin", "key-id"}, map[string]string{"ZEROSTACK_DATA_DIR": dir, "ZEROSTACK_PANEL_HOST": "panel.example.com", "ZEROSTACK_SECRET_KEY": secrets.GenerateKey()}},
		{"restore", []string{"restore", "--list"}, map[string]string{"ZEROSTACK_DATA_DIR": dir, "ZEROSTACK_PANEL_HOST": "panel.example.com", "ZEROSTACK_SECRET_KEY": secrets.GenerateKey()}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			gotD, gotArgs, _, calls := captureInstalledExec(t)
			var out, errOut bytes.Buffer
			code := run(tc.args, &out, &errOut)
			if code != 0 || *calls != 1 {
				t.Fatalf("run %v: code=%d calls=%d out=%q err=%q", tc.args, code, *calls, out.String(), errOut.String())
			}
			if gotD.Version != "v0.2.0" || len(*gotArgs) != len(tc.args)+1 || (*gotArgs)[1] != tc.args[0] {
				t.Fatalf("decision/args: %+v %v", *gotD, *gotArgs)
			}
		})
	}
}

func TestAdminRollbackRefusesFreshLease(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZEROSTACK_DATA_DIR", dir)
	prev := writeInstalled(t, dir, "v0.1.0")
	cur := writeInstalled(t, dir, "v0.2.0")
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, 'lease-token', ?)`,
		control.ControlLeaseKey, time.Now().UnixMilli()); err != nil {
		d.Close()
		t.Fatal(err)
	}
	schema := db.SchemaVersion()
	d.Close()
	if err := (launcher.State{Healthy: &cur}).Save(dir); err != nil {
		t.Fatal(err)
	}
	putRollback(t, dir, launcher.RollbackRecord{
		FromVersion: "v0.1.0", FromSchemaVersion: schema, FromInstalled: &prev, ToVersion: "v0.2.0",
		Snapshot: "pre-update-v0.1.0-to-v0.2.0.db",
	})
	code, _, errOut := runAdminRollback(t, "--restore-database")
	if code != 1 || !strings.Contains(errOut, "control is running") || !strings.Contains(errOut, "activity lease") ||
		!strings.Contains(errOut, "retry within") || !strings.Contains(errOut, "seconds") {
		t.Fatalf("fresh lease: %d %s", code, errOut)
	}
	if st, _ := launcher.Load(dir); st.Healthy == nil || st.Healthy.Version != "v0.2.0" {
		t.Fatalf("state changed with fresh lease: %+v", st)
	}
	if _, ok := rollbackRecord(t, dir); !ok {
		t.Fatal("rollback record changed with fresh lease")
	}
	// Once the lease is stale, a stopped control no longer blocks the rollback.
	raw, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.W.Exec(`UPDATE settings SET updated_at = ? WHERE key = ?`,
		time.Now().Add(-control.ControlLeaseStaleAfter-time.Second).UnixMilli(), control.ControlLeaseKey); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()
	code, _, errOut = runAdminRollback(t)
	if code != 0 {
		t.Fatalf("stale lease rollback: %d %s", code, errOut)
	}
	if st, _ := launcher.Load(dir); st.Healthy == nil || st.Healthy.Version != "v0.1.0" {
		t.Fatalf("rollback with stale lease: %+v", st)
	}
	if _, ok, err := db.ReadSetting(ctx, control.DBPath(dir), control.ControlLeaseKey); err != nil || ok {
		t.Fatalf("lease not cleared after rollback: ok=%v err=%v", ok, err)
	}
}

func TestRestoreRefusesFreshLeaseAndRunningControlLock(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, 'lease-token', ?)`,
		control.ControlLeaseKey, time.Now().UnixMilli()); err != nil {
		d.Close()
		t.Fatal(err)
	}
	d.Close()
	t.Setenv("ZEROSTACK_DATA_DIR", dir)
	t.Setenv("ZEROSTACK_PANEL_HOST", "panel.example.com")
	t.Setenv("ZEROSTACK_SECRET_KEY", secrets.GenerateKey())
	var out, errOut bytes.Buffer
	if code := run([]string{"restore", "--list"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "control is running") ||
		!strings.Contains(errOut.String(), "activity lease") || !strings.Contains(errOut.String(), "retry within") ||
		!strings.Contains(errOut.String(), "seconds") {
		t.Fatalf("restore with fresh lease: code=%d err=%q", code, errOut.String())
	}
	// Clear the lease and hold the directory shared like a running control: restore must still refuse.
	if err := db.DeleteSetting(ctx, control.DBPath(dir), control.ControlLeaseKey); err != nil {
		t.Fatal(err)
	}
	tmpDir := filepath.Join(dir, "control", "tmp")
	if err := os.MkdirAll(tmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	lock, err := fslock.LockShared(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	errOut.Reset()
	out.Reset()
	if code := run([]string{"restore", "--list"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "control or another restore command is running") {
		t.Fatalf("restore with shared lock: code=%d err=%q", code, errOut.String())
	}
}
