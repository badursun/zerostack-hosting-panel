//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package content

import "io/fs"

func linkCount(fs.FileInfo) uint64 { return 1 }
