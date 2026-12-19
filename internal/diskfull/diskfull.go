// Package diskfull recognizes out-of-space failures from the filesystem and SQLite so every
// write path can answer with the same API code (disk_full).
package diskfull

import (
	"errors"
	"syscall"

	"modernc.org/sqlite"
)

// sqliteFull is SQLITE_FULL (13). The extended result code keeps the primary code in its low
// byte.
const sqliteFull = 13

// IsFull reports whether err means the disk or quota is full: ENOSPC or EDQUOT from a
// filesystem, or SQLITE_FULL from a database write.
func IsFull(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) {
		return true
	}
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code()&0xff == sqliteFull {
		return true
	}
	return false
}
