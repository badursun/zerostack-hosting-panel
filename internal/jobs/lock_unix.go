//go:build unix

package jobs

import (
	"errors"
	"os"
	"syscall"
)

const lockFilesSupported = true

// tryFlock takes a non-blocking exclusive advisory lock on f. A held lock means another
// live process owns the file.
func tryFlock(f *os.File) (bool, error) {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	return false, err
}

func unlockFlock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
}
