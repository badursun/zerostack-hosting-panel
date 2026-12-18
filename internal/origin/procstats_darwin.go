//go:build darwin

package origin

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

// processStats returns CPU seconds via getrusage and the resident set size via ps (used by
// local development and tests on macOS; production Linux uses /proc/self/statm).
func processStats() (cpuSeconds float64, rssBytes int64) {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		cpuSeconds = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
			float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
	}
	out, err := exec.Command("/bin/ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err == nil {
		if kb, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64); err == nil {
			rssBytes = kb * 1024
		}
	}
	return cpuSeconds, rssBytes
}
