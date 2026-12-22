//go:build !unix

package jobs

import "os"

const lockFilesSupported = false

func tryFlock(*os.File) (bool, error) { return false, nil }
func unlockFlock(*os.File) error      { return nil }
