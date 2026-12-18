package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/control"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/launcher"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
	"github.com/badursun/zerostack-hosting-panel/internal/testsite"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

func TestSelfcheckCommand(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	d, err := db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('marker', 'kept', 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := testsite.Build(dir, testsite.Options{}); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := selfcheck([]string{"--data-dir", dir, "--db-copy"}, &out, &errOut); code != 0 {
		t.Fatalf("selfcheck: %d %s", code, errOut.String())
	}
	// The live database was not migrated or changed.
	d, err = db.Open(ctx, control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := d.R.QueryRow(`SELECT value FROM settings WHERE key = 'marker'`).Scan(&marker); err != nil || marker != "kept" {
		t.Fatalf("marker: %q %v", marker, err)
	}
	d.Close()
	// One damaged site does not block updates; a version that can read none of them is refused.
	if err := os.RemoveAll(filepath.Join(dir, "content", "sites", testsite.Alpha, "index")); err != nil {
		t.Fatal(err)
	}
	if code := selfcheck([]string{"--data-dir", dir, "--db-copy"}, &out, &errOut); code != 0 {
		t.Fatalf("one damaged site: %d %s", code, errOut.String())
	}
	if err := os.RemoveAll(filepath.Join(dir, "content", "sites")); err != nil {
		t.Fatal(err)
	}
	if code := selfcheck([]string{"--data-dir", dir, "--db-copy"}, &out, &errOut); code != 1 {
		t.Fatalf("no readable site: %d", code)
	}
	// A broken manifest fails the check.
	manifestPath := filepath.Join(dir, "content", manifest.FileName)
	if err := os.WriteFile(manifestPath, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errOut.Reset()
	if code := selfcheck([]string{"--data-dir", dir, "--db-copy"}, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "manifest") {
		t.Fatalf("broken manifest: %d %s", code, errOut.String())
	}
	// --db-copy is required.
	if code := selfcheck([]string{"--data-dir", dir}, &out, &errOut); code != 2 {
		t.Fatalf("without --db-copy: %d", code)
	}
}

// The pre-flight commands of a new version run with the real binary: selfcheck on a database
// copy and origin's own self-test, using the same build helper as the hand-over test.
func TestPreflightCommandsWithRealBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	bin := buildVersion(t, "v0.2.0")
	dir := t.TempDir()
	d, err := db.Open(context.Background(), control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if _, err := testsite.Build(dir, testsite.Options{}); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "ZEROSTACK_DATA_DIR="+dir, "ZEROSTACK_PANEL_HOST=panel.example.com")
	cmd := exec.Command(bin, "selfcheck", "--data-dir", dir, "--db-copy")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("selfcheck: %v\n%s", err, out)
	}
	cmd = exec.Command(bin, "origin", launcher.SelfTestFlag)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("origin --selftest: %v\n%s", err, out)
	}
}

func writeInstalled(t *testing.T, dataDir, version string) launcher.Installed {
	t.Helper()
	body := []byte("#!/bin/sh\necho " + version + "\n")
	path := update.BinaryPath(launcher.Releases(dataDir), version)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return launcher.Installed{Version: version, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
}

func putRollback(t *testing.T, dir string, rec launcher.RollbackRecord) {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(context.Background(), control.DBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, launcher.RollbackSettingKey, string(b)); err != nil {
		d.Close()
		t.Fatal(err)
	}
	d.Close()
}

func rollbackRecord(t *testing.T, dir string) (launcher.RollbackRecord, bool) {
	t.Helper()
	raw, ok, err := db.ReadSetting(context.Background(), control.DBPath(dir), launcher.RollbackSettingKey)
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		return launcher.RollbackRecord{}, false
	}
	rec, err := launcher.ParseRollback(raw)
	if err != nil {
		t.Fatal(err)
	}
	return rec, true
}

func runAdminRollback(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(append([]string{"admin", "rollback"}, args...), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestAdminRollback(t *testing.T) {
	ctx := context.Background()

	t.Run("installed previous release", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("ZEROSTACK_DATA_DIR", dir)
		prev := writeInstalled(t, dir, "v0.1.0")
		cur := writeInstalled(t, dir, "v0.2.0")
		d, err := db.Open(ctx, control.DBPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		schema := db.SchemaVersion()
		d.Close()
		if err := (launcher.State{Healthy: &cur}).Save(dir); err != nil {
			t.Fatal(err)
		}
		putRollback(t, dir, launcher.RollbackRecord{
			FromVersion: "v0.1.0", FromSchemaVersion: schema, FromInstalled: &prev,
			ToVersion: "v0.2.0", Snapshot: "pre-update-v0.1.0-to-v0.2.0.db",
		})
		code, out, errOut := runAdminRollback(t)
		if code != 0 {
			t.Fatalf("rollback: %d %s", code, errOut)
		}
		if !strings.Contains(out, "rolled back from v0.2.0 to v0.1.0") || !strings.Contains(out, "database kept") {
			t.Fatalf("output: %s", out)
		}
		st, _ := launcher.Load(dir)
		if st.Healthy == nil || st.Healthy.Version != "v0.1.0" || !containsString(st.Blocked, "v0.2.0") {
			t.Fatalf("state: %+v", st)
		}
		if _, ok := rollbackRecord(t, dir); ok {
			t.Fatal("rollback record left in settings")
		}
	})

	t.Run("previous was the embedded binary", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("ZEROSTACK_DATA_DIR", dir)
		cur := writeInstalled(t, dir, "v0.2.0")
		d, err := db.Open(ctx, control.DBPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		if err := (launcher.State{Healthy: &cur}).Save(dir); err != nil {
			t.Fatal(err)
		}
		putRollback(t, dir, launcher.RollbackRecord{
			FromVersion: "v0.1.0", FromSchemaVersion: db.SchemaVersion(), ToVersion: "v0.2.0",
			Snapshot: "pre-update-v0.1.0-to-v0.2.0.db",
		})
		code, out, errOut := runAdminRollback(t)
		if code != 0 {
			t.Fatalf("rollback: %d %s", code, errOut)
		}
		if !strings.Contains(out, "embedded binary") {
			t.Fatalf("output: %s", out)
		}
		st, _ := launcher.Load(dir)
		if st.Healthy != nil || !containsString(st.Blocked, "v0.2.0") {
			t.Fatalf("state: %+v", st)
		}
	})

	t.Run("schema advanced needs explicit snapshot restore", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("ZEROSTACK_DATA_DIR", dir)
		prev := writeInstalled(t, dir, "v0.1.0")
		cur := writeInstalled(t, dir, "v0.2.0")
		d, err := db.Open(ctx, control.DBPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		d.Close()
		snapshot := launcher.SnapshotName("v0.1.0", "v0.2.0")
		if err := os.WriteFile(filepath.Join(dir, "control", snapshot), []byte("old database"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := (launcher.State{Healthy: &cur}).Save(dir); err != nil {
			t.Fatal(err)
		}
		putRollback(t, dir, launcher.RollbackRecord{
			FromVersion: "v0.1.0", FromSchemaVersion: db.SchemaVersion() - 1, FromInstalled: &prev,
			ToVersion: "v0.2.0", Snapshot: snapshot,
		})
		code, _, errOut := runAdminRollback(t)
		if code != 1 || !strings.Contains(errOut, "--restore-database") {
			t.Fatalf("without flag: %d %s", code, errOut)
		}
		if st, _ := launcher.Load(dir); st.Healthy == nil || st.Healthy.Version != "v0.2.0" {
			t.Fatalf("state changed: %+v", st)
		}
		if b, _ := os.ReadFile(control.DBPath(dir)); string(b) == "old database" {
			t.Fatal("database restored without the flag")
		}
		code, out, errOut := runAdminRollback(t, "--restore-database")
		if code != 0 {
			t.Fatalf("with flag: %d %s", code, errOut)
		}
		if !strings.Contains(out, "database restored") {
			t.Fatalf("output: %s", out)
		}
		if b, err := os.ReadFile(control.DBPath(dir)); err != nil || string(b) != "old database" {
			t.Fatalf("database: %v %q", err, b)
		}
		st, _ := launcher.Load(dir)
		if st.Healthy == nil || st.Healthy.Version != "v0.1.0" {
			t.Fatalf("state: %+v", st)
		}
	})

	t.Run("trial or missing record is refused", func(t *testing.T) {
		dir := t.TempDir()
		t.Setenv("ZEROSTACK_DATA_DIR", dir)
		cur := writeInstalled(t, dir, "v0.2.0")
		if err := (launcher.State{Healthy: &cur, Trial: &launcher.Trial{Installed: cur}}).Save(dir); err != nil {
			t.Fatal(err)
		}
		code, _, errOut := runAdminRollback(t)
		if code != 1 || !strings.Contains(errOut, "trial") {
			t.Fatalf("trial: %d %s", code, errOut)
		}
		if err := (launcher.State{Healthy: &cur}).Save(dir); err != nil {
			t.Fatal(err)
		}
		code, _, errOut = runAdminRollback(t)
		if code != 1 || !strings.Contains(errOut, "no rollback record") {
			t.Fatalf("missing record: %d %s", code, errOut)
		}
	})
}

// A real binary that starts with itself on trial passes the health gate on its own and
// marks itself healthy in state.json.
func TestControlHealthGateWithRealBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}
	bin := buildVersion(t, "v0.2.0")
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	dir := t.TempDir()
	installed := launcher.Installed{Version: "v0.2.0", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
	path := update.BinaryPath(launcher.Releases(dir), "v0.2.0")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := (launcher.State{Trial: &launcher.Trial{Installed: installed, Attempts: 1}}).Save(dir); err != nil {
		t.Fatal(err)
	}
	var log logBuffer
	cmd := exec.Command(bin, "control")
	cmd.Env = append(os.Environ(),
		"ZEROSTACK_DATA_DIR="+dir, "ZEROSTACK_PANEL_HOST=panel.example.com",
		"ZEROSTACK_SECRET_KEY="+secretKeyForTest(t),
		"ZEROSTACK_CONTROL_ADDR="+freeAddr(t), "ZEROSTACK_ORIGIN_ADDR="+freeAddr(t),
		"ZEROSTACK_ORIGIN_ADMIN_ADDR="+freeAddr(t), "ZEROSTACK_PROXY=none",
		"ZEROSTACK_TRUSTED_PROXIES=127.0.0.1/32", "ZEROSTACK_SHUTDOWN_TIMEOUT=1s",
		"ZEROSTACK_BUSINESS_TZ=UTC", "ZEROSTACK_LOG_FORMAT=text",
	)
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan error, 1)
	go func() { stopped <- cmd.Wait() }()
	defer func() {
		_ = cmd.Process.Kill()
		if t.Failed() {
			t.Log(log.String())
		}
	}()
	deadline := time.Now().Add(30 * time.Second)
	for {
		st, err := launcher.Load(dir)
		if err == nil && st.Healthy != nil && st.Healthy.Version == "v0.2.0" && st.Trial == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("health gate did not mark the release healthy")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("control stopped with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("control did not stop")
	}
	if !strings.Contains(log.String(), "release on trial is healthy") {
		t.Fatalf("log: %s", log.String())
	}
}

func secretKeyForTest(t *testing.T) string {
	t.Helper()
	return secrets.GenerateKey()
}

func TestServeExitCode(t *testing.T) {
	if got := serveExitCode(nil); got != 0 {
		t.Fatalf("nil: %d", got)
	}
	if got := serveExitCode(context.Canceled); got != 0 {
		t.Fatalf("canceled: %d", got)
	}
	if got := serveExitCode(http.ErrServerClosed); got != 0 {
		t.Fatalf("server closed: %d", got)
	}
	if got := serveExitCode(control.ErrRestartForUpdate); got != 75 {
		t.Fatalf("restart: %d", got)
	}
	if got := serveExitCode(os.ErrInvalid); got != 1 {
		t.Fatalf("error: %d", got)
	}
}
