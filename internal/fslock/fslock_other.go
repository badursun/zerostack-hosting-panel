//go:build !unix

package fslock

import "os"

const lockFilesSupported = false

func tryExclusive(*os.File) (bool, error) { return false, nil }
func lockShared(*os.File) error           { return nil }
