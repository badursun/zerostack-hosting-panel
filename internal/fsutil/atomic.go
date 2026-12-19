// Package fsutil contains small filesystem helpers shared by the control plane.
package fsutil

import (
	"fmt"
	"os"
	"path/filepath"
)

// SyncObserver, when non-nil, is called after each successful file (atomic write) or
// directory sync. It is nil in production; tests use it to verify durability ordering.
var SyncObserver func(kind, path string)

// WriteFileAtomic writes data to path so that readers see either the old or the new file,
// never a partial one: temp file in the same directory, fsync, rename, fsync directory.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := CreateAtomic(path, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Abort()
		return err
	}
	return f.Commit()
}

// WriteFileAtomicNoDirSync is WriteFileAtomic without the final directory fsync. Use it only
// in a batch where the caller fsyncs the containing directory once before the files become
// visible (for example content objects promised by an index written afterwards).
func WriteFileAtomicNoDirSync(path string, data []byte, perm os.FileMode) error {
	f, err := CreateAtomic(path, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Abort()
		return err
	}
	return f.CommitNoDirSync()
}

// AtomicFile is a temp file that replaces its target on Commit.
type AtomicFile struct {
	*os.File
	target string
	done   bool
}

// CreateAtomic starts an atomic write of path. Call Commit or Abort.
func CreateAtomic(path string, perm os.FileMode) (*AtomicFile, error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-"+filepath.Base(path)+"-*")
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return &AtomicFile{File: f, target: path}, nil
}

// CommitNoDirSync flushes the temp file and renames it over the target without fsyncing the
// containing directory; the caller must fsync it once before other files refer to this one.
func (a *AtomicFile) CommitNoDirSync() error {
	if a.done {
		return fmt.Errorf("atomic file %s already finished", a.target)
	}
	a.done = true
	if err := a.Sync(); err != nil {
		a.Close()
		os.Remove(a.Name())
		return err
	}
	if SyncObserver != nil {
		SyncObserver("file", a.target)
	}
	if err := a.Close(); err != nil {
		os.Remove(a.Name())
		return err
	}
	if err := os.Rename(a.Name(), a.target); err != nil {
		os.Remove(a.Name())
		return err
	}
	return nil
}

// Commit flushes and renames the temp file over the target and fsyncs its directory.
func (a *AtomicFile) Commit() error {
	if err := a.CommitNoDirSync(); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(a.target))
}

// Abort discards the temp file.
func (a *AtomicFile) Abort() {
	if a.done {
		return
	}
	a.done = true
	a.Close()
	os.Remove(a.Name())
}

// SyncDir fsyncs a directory so a rename inside it is durable.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	err = d.Sync()
	if err == nil && SyncObserver != nil {
		SyncObserver("dir", dir)
	}
	return err
}
