//go:build unix

package control

import (
	"math"
	"syscall"
)

// defaultFreeDisk reports the bytes available to the control process on the filesystem holding dir.
func defaultFreeDisk(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	avail := uint64(st.Bavail) * uint64(st.Bsize)
	if avail > math.MaxInt64 {
		return math.MaxInt64, nil
	}
	return int64(avail), nil
}

// diskUse returns the used bytes of the file system that holds dir and what it can hold.
func diskUse(dir string) (used, total int64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, 0
	}
	size := int64(st.Bsize)
	used = int64(st.Blocks-st.Bfree) * size
	return used, used + int64(st.Bavail)*size
}
