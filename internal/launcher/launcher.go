// Package launcher decides, at process start and before any subcommand runs, which ZeroStack
// binary should serve this process: the one that is running (embedded in the image or
// installed by the operator) or a newer verified release installed by the in-app updater
// under <data dir>/releases (ADR-0006).
//
// The decision point exists from the very first build because it cannot be added to binaries
// that are already deployed. Installing and verifying releases is implemented in phase P9;
// until then Select always chooses the running binary and says why.
package launcher

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Decision is the launcher's choice.
type Decision struct {
	// Exec is the binary to exec into; empty means "keep running this process".
	Exec string
	// Reason explains the decision for the startup log.
	Reason string
}

// Select inspects dataDir and returns the decision. It never fails: any problem with the
// releases directory results in running the current binary.
func Select(dataDir string) Decision {
	if dataDir == "" {
		return Decision{Reason: "no data directory configured"}
	}
	releases := filepath.Join(dataDir, "releases")
	if _, err := os.Stat(filepath.Join(releases, "current")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Decision{Reason: "no installed release; running this binary"}
		}
		return Decision{Reason: "releases directory unreadable; running this binary"}
	}
	return Decision{Reason: "installed releases are ignored by this build (in-app updates not available yet); running this binary"}
}
