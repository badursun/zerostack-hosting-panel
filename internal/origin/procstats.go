//go:build linux

package origin

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// processStats returns the process CPU time in seconds and resident set size in bytes
// (Linux: getrusage + /proc/self/statm).
func processStats() (cpuSeconds float64, rssBytes int64) {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		cpuSeconds = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 +
			float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
	}
	if b, err := os.ReadFile("/proc/self/statm"); err == nil {
		fields := strings.Fields(string(b))
		if len(fields) >= 2 {
			if pages, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
				rssBytes = pages * int64(os.Getpagesize())
			}
		}
	}
	return cpuSeconds, rssBytes
}
