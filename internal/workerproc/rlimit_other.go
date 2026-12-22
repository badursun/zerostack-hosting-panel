//go:build !linux

package workerproc

// applyMemoryLimit is only enforced on Linux; on other systems the child still has a timeout and
// stack limit, and tests for the OS memory limit are skipped there.
func applyMemoryLimit(int64) error { return nil }
