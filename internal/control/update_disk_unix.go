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
