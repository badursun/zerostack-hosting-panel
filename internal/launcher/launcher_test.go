package launcher

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

type fx struct {
	t   *testing.T
	dir string
}

func newFx(t *testing.T) fx {
	dir := t.TempDir()
	for _, d := range []string{"releases", "control"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return fx{t, dir}
}

func (f fx) install(version string) Installed {
	f.t.Helper()
	body := []byte("#!/bin/sh\necho \"" + version + " $ZEROSTACK_LAUNCHED $*\"\n")
	path := update.BinaryPath(Releases(f.dir), version)
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, body, 0o755); err != nil {
		f.t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	return Installed{Version: version, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(body))}
}

func (f fx) save(s State) {
	f.t.Helper()
	if err := s.Save(f.dir); err != nil {
		f.t.Fatal(err)
	}
}

func (f fx) state() State {
	f.t.Helper()
	s, err := Load(f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f fx) control(running string) Decision {
	return Select(Options{DataDir: f.dir, Running: running, Control: true})
}

func (f fx) origin(running string) Decision {
	return Select(Options{DataDir: f.dir, Running: running})
}

func (f fx) write(name, body string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.dir, "control", name), []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f fx) read(name string) string {
	b, err := os.ReadFile(filepath.Join(f.dir, "control", name))
	if err != nil {
		return "(none)"
	}
	return string(b)
}

func (f fx) snapshotDB(name, marker string, session bool) {
	f.t.Helper()
	path := filepath.Join(f.dir, "control", name)
	d, err := db.Open(context.Background(), path)
	if err != nil {
		f.t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('marker', ?, 1)`, marker); err != nil {
		d.Close()
		f.t.Fatal(err)
	}
	if session {
		if _, err := d.W.Exec(`INSERT INTO sessions (id_hash, created_at, last_seen_at, expires_at, ip, user_agent)
			VALUES (x'0102', 1, 1, 9999999999999, '192.0.2.1', 'test')`); err != nil {
			d.Close()
			f.t.Fatal(err)
		}
	}
	d.Close()
}

func TestStaysWithThisBinary(t *testing.T) {
	f := newFx(t)
	good := f.install("v0.2.0")
	damaged := good
	damaged.SHA256 = strings.Repeat("0", 64)
	for name, c := range map[string]struct {
		state string
		s     *State
		o     Options
	}{
		"no data directory":         {o: Options{Running: "v0.1.0"}},
		"nothing installed":         {s: &State{}, o: Options{DataDir: f.dir, Running: "v0.1.0"}},
		"same version":              {s: &State{Healthy: &good}, o: Options{DataDir: f.dir, Running: "v0.2.0"}},
		"newer image than release":  {s: &State{Healthy: &good}, o: Options{DataDir: f.dir, Running: "v0.10.0"}},
		"development build":         {s: &State{Healthy: &good}, o: Options{DataDir: f.dir, Running: "dev"}},
		"edge build":                {s: &State{Healthy: &good}, o: Options{DataDir: f.dir, Running: "edge-0123abc"}},
		"changed binary":            {s: &State{Healthy: &damaged}, o: Options{DataDir: f.dir, Running: "v0.1.0"}},
		"path in the version":       {s: &State{Healthy: &Installed{Version: "v0.2.0/../v0.2.0"}}, o: Options{DataDir: f.dir, Running: "v0.1.0"}},
		"release with another name": {s: &State{Healthy: &good}, o: Options{DataDir: f.dir, Running: "v0.1.0", Launched: "v0.2.0"}},
		"broken state":              {state: "{", o: Options{DataDir: f.dir, Running: "v0.1.0"}},
	} {
		if c.s != nil {
			f.save(*c.s)
		} else if c.state != "" {
			os.WriteFile(filepath.Join(Releases(f.dir), stateFile), []byte(c.state), 0o644)
		}
		for _, control := range []bool{true, false} {
			c.o.Control = control
			if d := Select(c.o); d.Exec != "" || d.Reason == "" {
				t.Errorf("%s (control %v): %+v", name, control, d)
			}
		}
	}
}

func TestHealthyReleaseServesBoth(t *testing.T) {
	f := newFx(t)
	h := f.install("v0.2.0")
	f.save(State{Healthy: &h})
	want := update.BinaryPath(Releases(f.dir), "v0.2.0")
	if c, o := f.control("v0.1.0"), f.origin("v0.1.0"); c.Exec != want || o.Exec != want {
		t.Fatalf("control %+v origin %+v", c, o)
	}
}

func TestFailedTrialIsTakenBack(t *testing.T) {
	f := newFx(t)
	old, next := f.install("v0.2.0"), f.install("v0.3.0")
	snapshot := SnapshotName("v0.2.0", "v0.3.0")
	f.write(Database, "changed by v0.3.0")
	f.write(Database+"-wal", "log of v0.3.0")
	f.write(Database+"-shm", "x")
	f.snapshotDB(snapshot, "as it was", true)
	f.save(State{Healthy: &old, Trial: &Trial{Installed: next, Snapshot: snapshot}})

	for i := 1; i <= MaxAttempts; i++ {
		// Sites stay with the proven release all the time.
		if d := f.origin("v0.1.0"); d.Version != "v0.2.0" {
			t.Fatalf("origin during the trial: %+v", d)
		}
		if d := f.control("v0.1.0"); d.Version != "v0.3.0" || f.state().Trial.Attempts != i {
			t.Fatalf("attempt %d: %+v", i, d)
		}
		if d := f.control("v0.3.0"); d.Exec != "" { // the release itself, once started
			t.Fatalf("the release on trial starts another: %+v", d)
		}
	}
	if f.read(Database) != "changed by v0.3.0" {
		t.Fatal("database touched during the trial")
	}
	d := f.control("v0.1.0")
	if d.Version != "v0.2.0" || d.TakenBack != "v0.3.0" {
		t.Fatalf("after the trial: %+v", d)
	}
	restored, err := db.Open(context.Background(), filepath.Join(f.dir, "control", Database))
	if err != nil {
		t.Fatal(err)
	}
	marker, _, err := db.ReadSetting(context.Background(), filepath.Join(f.dir, "control", Database), "marker")
	restored.Close()
	if err != nil || marker != "as it was" || f.read(Database+"-wal") != "(none)" || f.read(Database+"-shm") != "(none)" {
		t.Fatalf("database marker %q err=%v, log %q", marker, err, f.read(Database+"-wal"))
	}
	if s := f.state(); s.Trial != nil || !slices.Equal(s.Blocked, []string{"v0.3.0"}) || s.Healthy.Version != "v0.2.0" {
		t.Fatalf("state: %+v", s)
	}
	if d := f.control("v0.1.0"); d.Version != "v0.2.0" || d.TakenBack != "" {
		t.Fatalf("next start: %+v", d)
	}
}

func TestTrialThatCannotRun(t *testing.T) {
	f := newFx(t)
	next := f.install("v0.3.0")
	os.Remove(update.BinaryPath(Releases(f.dir), "v0.3.0"))
	f.write(Database, "new")
	f.save(State{Trial: &Trial{Installed: next, Snapshot: "../control/" + Database}})
	// A snapshot that is not one of ours: nothing is replaced, and the panel still starts.
	if d := f.control("v0.1.0"); d.Exec != "" || d.TakenBack != "" || f.read(Database) != "new" {
		t.Fatalf("bad snapshot name: %+v", d)
	}
	// Without a snapshot there was no change to the database.
	f.save(State{Trial: &Trial{Installed: next}})
	if d := f.control("v0.1.0"); d.Exec != "" || d.TakenBack != "v0.3.0" || f.read(Database) != "new" {
		t.Fatalf("missing binary: %+v", d)
	}
}

func TestInterruptedTakeBackIsRepeated(t *testing.T) {
	f := newFx(t)
	next := f.install("v0.3.0")
	snapshot := SnapshotName("v0.1.0", "v0.3.0")
	trial := State{Trial: &Trial{Installed: next, Attempts: MaxAttempts, Snapshot: snapshot}}
	f.snapshotDB(snapshot, "as it was", false)
	f.write(Database, "half way")
	f.save(trial)
	marker := func() string {
		v, _, err := db.ReadSetting(context.Background(), filepath.Join(f.dir, "control", Database), "marker")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if d := f.control("v0.1.0"); d.TakenBack == "" || marker() != "as it was" {
		t.Fatalf("%+v marker=%q", d, marker())
	}
	f.save(trial) // as if it had stopped before the state was written
	if d := f.control("v0.1.0"); d.TakenBack == "" || marker() != "as it was" {
		t.Fatalf("again: %+v marker=%q", d, marker())
	}
}

// TestRunHelper is not a test: TestRun starts this binary again to let it exec.
func TestRunHelper(t *testing.T) {
	dir := os.Getenv("LAUNCHER_TEST_DIR")
	if dir == "" {
		t.Skip("only as a subprocess")
	}
	d := Select(Options{DataDir: dir, Running: "v0.1.0"})
	t.Fatal(d.Run([]string{"zerostack", "origin", "--config", "x"}, append(os.Environ(), LaunchedEnv+"=v0.0.1")))
}

func TestRun(t *testing.T) {
	f := newFx(t)
	h := f.install("v0.2.0")
	f.save(State{Healthy: &h})
	cmd := exec.Command(os.Args[0], "-test.run=^TestRunHelper$")
	cmd.Env = append(os.Environ(), "LAUNCHER_TEST_DIR="+f.dir)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "v0.2.0 v0.2.0 origin --config x" {
		t.Fatalf("%v: %s", err, out)
	}
	if err := (Decision{Exec: filepath.Join(f.dir, "missing")}).Run(nil, nil); err == nil {
		t.Fatal("no error for a missing binary")
	}
}

func TestSelectAdminUsesNewestHealthyReleaseAndIgnoresTrial(t *testing.T) {
	f := newFx(t)
	healthy := f.install("v0.2.0")
	trial := f.install("v0.3.0")
	f.save(State{Healthy: &healthy, Trial: &Trial{Installed: trial, Attempts: 1}})
	d := SelectAdmin(f.dir, "v0.1.0", "")
	if d.Version != "v0.2.0" || d.Exec != update.BinaryPath(Releases(f.dir), "v0.2.0") {
		t.Fatalf("admin decision: %+v", d)
	}
	if s := f.state(); s.Trial == nil || s.Trial.Attempts != 1 || s.Trial.Version != "v0.3.0" {
		t.Fatalf("admin selection touched the trial: %+v", s)
	}
	if d := SelectAdmin(f.dir, "v0.2.0", ""); d.Exec != "" {
		t.Fatalf("current healthy release selected again: %+v", d)
	}
	if d := SelectAdmin(f.dir, "v0.3.0", ""); d.Exec != "" {
		t.Fatalf("older healthy release selected over newer binary: %+v", d)
	}
	damaged := healthy
	damaged.SHA256 = strings.Repeat("0", 64)
	f.save(State{Healthy: &damaged, Trial: &Trial{Installed: trial, Attempts: 1}})
	if d := SelectAdmin(f.dir, "v0.1.0", ""); d.Exec != "" {
		t.Fatalf("damaged installed release selected: %+v", d)
	}
}

func TestFailedTrialRestoreClearsSessions(t *testing.T) {
	f := newFx(t)
	old, next := f.install("v0.2.0"), f.install("v0.3.0")
	ctx := context.Background()
	path := filepath.Join(f.dir, "control", Database)
	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.W.Exec(`INSERT INTO sessions (id_hash, created_at, last_seen_at, expires_at, ip, user_agent)
		VALUES (x'0102', 1, 1, 9999999999999, '192.0.2.1', 'test')`); err != nil {
		d.Close()
		t.Fatal(err)
	}
	snapshot := SnapshotName("v0.2.0", "v0.3.0")
	if err := d.Snapshot(ctx, filepath.Join(f.dir, "control", snapshot)); err != nil {
		d.Close()
		t.Fatal(err)
	}
	d.Close()
	f.save(State{Healthy: &old, Trial: &Trial{Installed: next, Attempts: MaxAttempts, Snapshot: snapshot}})
	if d := f.control("v0.1.0"); d.TakenBack != "v0.3.0" {
		t.Fatalf("take back: %+v", d)
	}
	restored, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var sessions int
	if err := restored.R.QueryRow(`SELECT count(*) FROM sessions`).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("sessions survived automatic restore: %d", sessions)
	}
}
