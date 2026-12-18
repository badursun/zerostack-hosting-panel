//go:build unix

package launcher

import (
	"os"
	"strings"
	"syscall"
)

// Run replaces this process by the chosen binary, with the same arguments. It only returns on
// failure, and then this process goes on.
func (d Decision) Run(args, env []string) error {
	clean := make([]string, 0, len(env)+1)
	for _, e := range env {
		if !strings.HasPrefix(e, LaunchedEnv+"=") {
			clean = append(clean, e)
		}
	}
	argv := append([]string{d.Exec}, args[min(1, len(args)):]...)
	if _, err := os.Stat(d.Exec); err != nil {
		return err
	}
	return syscall.Exec(d.Exec, argv, append(clean, LaunchedEnv+"="+d.Version))
}
