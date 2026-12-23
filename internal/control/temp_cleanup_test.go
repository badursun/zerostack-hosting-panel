package control

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/fslock"
)

func TestCleanupTempOrphans(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	tmp := filepath.Join(dataDir, "control", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	mk := func(name string, dir bool) string {
		path := filepath.Join(tmp, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		var err error
		if dir {
			err = os.Mkdir(path, 0o700)
		} else {
			err = os.WriteFile(path, []byte("x"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	var remove []string
	for _, name := range []string{"upload-123.zip", "file-456", "url-789.zip", "git-1.zip"} {
		remove = append(remove, mk(name, false))
	}
	for _, name := range []string{"minify-1", "backup-1", "restore-1", "manifest-1", "audit-download-1", "audit-archive-1", "images-1", "recover-1"} {
		remove = append(remove, mk(name, true))
	}
	// Unrelated names, nested entries and symbolic links must never be touched.
	keep := []string{
		mk("notes.txt", false),
		mk("other-1", false),
		mk("sub/upload-1.zip", false),
	}
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "data")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(tmp, "upload-777.zip")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, outside, target, link)

	removed, busy, err := cleanupTempOrphans(dataDir)
	if err != nil || busy {
		t.Fatalf("cleanup: removed=%v busy=%v err=%v", removed, busy, err)
	}
	if len(removed) != len(remove) {
		t.Fatalf("removed %d entries, want %d: %v", len(removed), len(remove), removed)
	}
	for _, p := range remove {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	for _, p := range keep {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("%s was removed or changed: %v", p, err)
		}
	}
	// A missing directory is harmless.
	if _, _, err := cleanupTempOrphans(filepath.Join(dataDir, "none")); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupTempOrphansRespectsLiveTempLock(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	tmp := filepath.Join(dataDir, "control", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(tmp, "restore-123")
	if err := os.Mkdir(stale, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stale, "part"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// While another process uses control/tmp it holds a shared lock; even an old leftover
	// must stay untouched.
	live, err := fslock.LockShared(tmp)
	if err != nil {
		t.Fatal(err)
	}
	removed, busy, err := cleanupTempOrphans(dataDir)
	if err != nil || !busy || len(removed) != 0 {
		t.Fatalf("cleanup while temp is in use: removed=%v busy=%v err=%v", removed, busy, err)
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("leftover removed while a process held the shared lock: %v", err)
	}
	// The lock disappears when its holder dies/closes; the next start cleans the leftover.
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	removed, busy, err = cleanupTempOrphans(dataDir)
	if err != nil || busy || len(removed) != 1 {
		t.Fatalf("cleanup after holder closed: removed=%v busy=%v err=%v", removed, busy, err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale directory still exists: %v", err)
	}
}

func TestCleanupTempOrphansDoesNotFollowTmpSymlink(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(real, "upload-1.zip")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "control"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dataDir, "control", "tmp")); err != nil {
		t.Fatal(err)
	}
	removed, busy, err := cleanupTempOrphans(dataDir)
	if err != nil || busy || len(removed) != 0 {
		t.Fatalf("cleanup through symlinked tmp: removed=%v busy=%v err=%v", removed, busy, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("file outside a symlinked tmp was touched")
	}
}

func TestControlHoldsDataDirectoryLock(t *testing.T) {
	t.Parallel()
	if !fslock.Supported {
		t.Skip("advisory file locks are not supported on this platform")
	}
	e := newEnv(t)
	dir := filepath.Join(e.s.cfg.DataDir, "control", "tmp")
	if lock, ok, err := fslock.TryExclusivePath(dir); err != nil {
		t.Fatal(err)
	} else if ok {
		lock.Close()
		t.Fatal("exclusive lock acquired while control is running")
	}
	if err := e.s.Close(); err != nil {
		t.Fatal(err)
	}
	lock, ok, err := fslock.TryExclusivePath(dir)
	if err != nil || !ok {
		t.Fatalf("exclusive lock after close: ok=%v err=%v", ok, err)
	}
	lock.Close()
}
