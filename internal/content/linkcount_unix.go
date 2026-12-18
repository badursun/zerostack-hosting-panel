//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package content

import (
	"io/fs"
	"syscall"
)

// linkCount returns the number of hard links of an opened file. Objects and derivatives
// written by the store have exactly one; an extra link planted from outside is refused.
func linkCount(st fs.FileInfo) uint64 {
	if sys, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(sys.Nlink)
	}
	return 1
}
