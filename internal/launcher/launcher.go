// Package launcher decides, at process start and before any subcommand runs, which ZeroStack
// binary should serve this process: the one that is running (embedded in the image or
// installed by the operator) or a newer release installed by the in-app updater under
// <data dir>/releases (ADR-0006).
//
// Control starts a new release on trial. Only a release that control found healthy is used by
// origin, so a bad one never serves a site. A trial that does not become healthy in MaxAttempts
// starts is taken back: the database is put back as it was before and the release is not tried
// again. The rules must stay compatible forever, because the launcher that decides is the one of
// the installed image, however old it is.
package launcher

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"golang.org/x/mod/semver"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/fsutil"
	"github.com/badursun/zerostack-hosting-panel/internal/update"
)

const (
	// MaxAttempts is how often a release on trial is started.
	MaxAttempts = 2
	// LaunchedEnv carries the version a binary was started as. One that then says it is another
	// version would otherwise be started again and again.
	LaunchedEnv = "ZEROSTACK_LAUNCHED"
	// ImageVersionEnv carries the version of the binary (usually the container image's embedded
	// binary) that handed over to an installed release, so the panel can show an older image.
	ImageVersionEnv = "ZEROSTACK_IMAGE_VERSION"

	stateFile = "state.json"
)

// Installed is a release on disk with what its signed description said about the binary.
type Installed struct {
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

// Trial is a release that has not been found healthy yet.
type Trial struct {
	Installed
	Attempts int `json:"attempts"`
	// Snapshot is the database from before the update, a file in <data dir>/control.
	Snapshot string `json:"snapshot"`
}

// State is <data dir>/releases/state.json. Control writes it, origin only reads it.
type State struct {
	Healthy *Installed `json:"healthy,omitempty"`
	Trial   *Trial     `json:"trial,omitempty"`
	Blocked []string   `json:"blocked,omitempty"` // versions that failed their trial
}

// Releases is the directory of the installed releases.
func Releases(dataDir string) string { return filepath.Join(dataDir, "releases") }

// Load reads the state. Without a file it is empty.
func Load(dataDir string) (State, error) {
	var s State
	b, err := os.ReadFile(filepath.Join(Releases(dataDir), stateFile))
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return State{}, fmt.Errorf("release state: %w", err)
	}
	return s, nil
}

// Save writes the state so that a reader sees either the old or the new one.
func (s State) Save(dataDir string) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(Releases(dataDir), stateFile), b, 0o644)
}

// Options describe the process that asks.
type Options struct {
	DataDir  string
	Running  string // version of this binary
	Control  bool   // control may start a trial and take it back; origin may not
	Launched string // value of LaunchedEnv
}

// Decision is the launcher's choice.
type Decision struct {
	// Exec is the binary to exec into; empty means "keep running this process".
	Exec    string
	Version string
	// Reason explains the decision for the startup log.
	Reason string
	// TakenBack is the release whose trial just failed, if any.
	TakenBack string
}

// Select returns the decision. It never fails: whatever is wrong with the installed releases,
// this binary can still run.
func Select(o Options) Decision {
	stay := func(reason string) Decision { return Decision{Reason: reason + "; running this binary"} }
	switch {
	case o.DataDir == "":
		return stay("no data directory configured")
	case !update.ValidVersion(o.Running):
		return stay("this is not a released version, so installed releases are ignored")
	case o.Launched != "" && o.Launched != o.Running:
		return stay(fmt.Sprintf("started as %s but this is %s", o.Launched, o.Running))
	}
	state, err := Load(o.DataDir)
	if err != nil {
		return stay("release state unreadable: " + err.Error())
	}
	takenBack := ""
	if t := state.Trial; t != nil && o.Control {
		switch {
		case t.Version == o.Running:
			return stay("release on trial")
		case t.Attempts < MaxAttempts && newer(t.Version, o.Running) && usable(o.DataDir, t.Installed) == nil:
			// Counted before it starts: a crash right at the start must count too. If that cannot
			// be written, the trial could go on forever, so it does not start.
			t.Attempts++
			if err := state.Save(o.DataDir); err == nil {
				return Decision{Exec: update.BinaryPath(Releases(o.DataDir), t.Version), Version: t.Version,
					Reason: fmt.Sprintf("starting %s on trial (%d of %d)", t.Version, t.Attempts, MaxAttempts)}
			}
			return stay("release state not writable, trial not started")
		default:
			if err := takeBack(o.DataDir, &state); err != nil {
				return stay("trial of " + t.Version + " failed and could not be taken back: " + err.Error())
			}
			takenBack = t.Version
		}
	}
	d := stay("no newer installed release")
	if h := state.Healthy; h != nil && newer(h.Version, o.Running) {
		if err := usable(o.DataDir, *h); err != nil {
			d = stay("installed release " + h.Version + " not usable: " + err.Error())
		} else {
			d = Decision{Exec: update.BinaryPath(Releases(o.DataDir), h.Version), Version: h.Version, Reason: "installed release " + h.Version}
		}
	}
	d.TakenBack = takenBack
	return d
}

// SelectAdmin returns the binary administrative and recovery commands should run: the newest
// usable healthy installed release if it is newer than this binary. It never starts, counts
// or takes back a trial; a trial is left for the launcher on the next control start.
func SelectAdmin(dataDir, running, launched string) Decision {
	return Select(Options{DataDir: dataDir, Running: running, Control: false, Launched: launched})
}

// newer also is false when either is not a release version: a path is never built from one.
func newer(v, than string) bool {
	return update.ValidVersion(v) && update.ValidVersion(than) && semver.Compare(v, than) > 0
}

func usable(dataDir string, i Installed) error {
	if !update.ValidVersion(i.Version) {
		return update.ErrInvalid
	}
	return update.Check(update.BinaryPath(Releases(dataDir), i.Version), update.Asset{SHA256: i.SHA256, Size: i.Size})
}

// takeBack ends a failed trial. If it is interrupted the trial is still in the state, so the next
// start does it again from the beginning.
func takeBack(dataDir string, s *State) error {
	if s.Trial.Snapshot != "" {
		if err := restoreDatabase(filepath.Join(dataDir, "control"), s.Trial.Snapshot); err != nil {
			return err
		}
	}
	if !slices.Contains(s.Blocked, s.Trial.Version) {
		s.Blocked = append(s.Blocked, s.Trial.Version)
	}
	s.Trial = nil
	return s.Save(dataDir)
}

// Database is the file name of the control database.
const Database = "zerostack.db"

var snapshotRe = regexp.MustCompile(`^pre-update-[a-z0-9.-]{1,80}\.db$`)

// SnapshotName names the database copy made before an update.
func SnapshotName(from, to string) string { return "pre-update-" + from + "-to-" + to + ".db" }

func restoreDatabase(dir, snapshot string) error {
	if !snapshotRe.MatchString(snapshot) {
		return errors.New("invalid snapshot name")
	}
	src, err := os.Open(filepath.Join(dir, snapshot))
	if err != nil {
		return err
	}
	defer src.Close()
	live := filepath.Join(dir, Database)
	dst, err := fsutil.CreateAtomic(live, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Abort()
		return err
	}
	// The log of the failed version must be gone before the old database takes its place: SQLite
	// would play it into a file it does not belong to.
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(live + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			dst.Abort()
			return err
		}
	}
	if err := dst.Commit(); err != nil {
		return err
	}
	// Sessions from the snapshot cannot stay valid after a rollback.
	return db.ClearSessions(context.Background(), live)
}
