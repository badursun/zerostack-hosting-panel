//go:build linux

package workerproc

import "syscall"

// applyMemoryLimit uses RLIMIT_DATA, which Linux counts anonymous mappings against. RLIMIT_AS is
// not used because the Go runtime reserves a large virtual address range even when idle.
func applyMemoryLimit(bytes int64) error {
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_DATA, &lim); err != nil {
		return err
	}
	v := uint64(bytes)
	if lim.Max != ^uint64(0) && lim.Max < v {
		v = lim.Max
	}
	lim.Cur = v
	lim.Max = v
	return syscall.Setrlimit(syscall.RLIMIT_DATA, &lim)
}
