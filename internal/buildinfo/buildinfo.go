// Package buildinfo holds version information injected at link time:
//
//	-ldflags "-X github.com/badursun/zerostack-hosting-panel/internal/buildinfo.Version=v0.1.0 ..."
package buildinfo

import (
	"fmt"
	"runtime"
)

var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// IsRelease reports whether this binary was built from a release tag (not a dev build).
func IsRelease() bool { return Version != "dev" && Version != "" }

// String is the human-readable version line printed by `zerostack version`.
func String() string {
	return fmt.Sprintf("zerostack %s (commit %s, built %s, %s %s/%s)",
		Version, Commit, Date, runtime.Version(), runtime.GOOS, runtime.GOARCH)
}
