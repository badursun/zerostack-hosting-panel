package backup

import (
	"fmt"
	"syscall"
	"testing"
)

func TestErrorCodeRecognizesDiskFull(t *testing.T) {
	for _, err := range []error{
		syscall.ENOSPC,
		fmt.Errorf("write manifest: %w", syscall.ENOSPC),
		fmt.Errorf("quota: %w", syscall.EDQUOT),
	} {
		if got := ErrorCode(err); got != "disk_full" {
			t.Errorf("%v: got %q, want disk_full", err, got)
		}
	}
}
