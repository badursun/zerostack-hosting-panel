package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanupTempOrphans(t *testing.T) {
	dataDir := t.TempDir()
	tmp := filepath.Join(dataDir, "control", "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	old := now.Add(-2 * time.Hour)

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
		if err := os.Chtimes(path, old, old); err != nil {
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
	// Recent entries may belong to another process that is still using them.
	recent := filepath.Join(tmp, "upload-999.zip")
	if err := os.WriteFile(recent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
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
	if err := os.Chtimes(link, old, old); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, recent, outside, target, link)

	removed, err := cleanupTempOrphans(dataDir, now, time.Hour)
	if err != nil {
		t.Fatal(err)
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
	// A missing directory and a non-directory tmp path are harmless.
	if _, err := cleanupTempOrphans(filepath.Join(dataDir, "none"), now, time.Hour); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupTempOrphansDoesNotFollowTmpSymlink(t *testing.T) {
	dataDir := t.TempDir()
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(real, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(real, "upload-1.zip")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "control"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dataDir, "control", "tmp")); err != nil {
		t.Fatal(err)
	}
	removed, err := cleanupTempOrphans(dataDir, time.Now(), time.Hour)
	if err != nil || len(removed) != 0 {
		t.Fatalf("cleanup through symlinked tmp: removed=%v err=%v", removed, err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("file outside a symlinked tmp was touched")
	}
}
