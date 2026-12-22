//go:build !unix

package control

import "errors"

func defaultFreeDisk(string) (int64, error) {
	return 0, errors.New("free disk space is not supported on this platform")
}

func diskUse(string) (used, total int64) { return 0, 0 }
