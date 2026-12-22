//go:build race

package workerproc

// The race detector reserves very large address ranges at startup; RLIMIT_DATA is left alone in
// race-enabled development builds so that the worker can still start. Release builds enforce it.
const raceBuild = true
