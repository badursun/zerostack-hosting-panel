// Package fslock holds advisory locks on paths shared by processes (for example a directory
// on a Docker volume used by control and an admin restore). A lock disappears when the process
// or file descriptor goes away, so a crashed holder never leaves a stale lock.
package fslock

import (
	"io/fs"
	"os"
)

// ErrBusy means another open file description holds an exclusive lock.
var ErrBusy = fs.ErrExist

// Supported reports whether this platform implements advisory file locks.
const Supported = lockFilesSupported

// TryExclusivePath opens an existing path and tries a non-blocking exclusive lock. The
// caller must Close the file when done; ok=false means another process currently holds a lock.
func TryExclusivePath(path string) (f *os.File, ok bool, err error) {
	f, err = os.Open(path)
	if err != nil {
		return nil, false, err
	}
	ok, err = tryExclusive(f)
	if err != nil || !ok {
		_ = f.Close()
		return nil, false, err
	}
	return f, true, nil
}

// LockShared opens an existing path and takes a shared lock, blocking only if an exclusive
// lock is being held for a moment (for example at startup cleanup). Close releases it.
func LockShared(path string) (*os.File, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	if err := lockShared(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
