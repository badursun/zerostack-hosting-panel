//go:build !linux && !darwin

package origin

func processStats() (cpuSeconds float64, rssBytes int64) { return 0, 0 }
