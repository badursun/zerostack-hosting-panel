package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSpaceReserveReleasesAndRearmsWhenDiskIsTight(t *testing.T) {
	path := filepath.Join(t.TempDir(), spaceReserveFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	free := int64(100 << 20)
	r := &spaceReserve{path: path, size: 4096, available: func(string) (int64, error) { return free, nil }}
	r.mu.Lock()
	r.armLocked()
	r.mu.Unlock()
	st, err := os.Stat(path)
	if err != nil || st.Size() != 4096 {
		t.Fatalf("armed reserve: %v %v", st, err)
	}
	// Plenty of room: recovery operations do not churn the reserve.
	done := r.beginRecoverySpace()
	if _, err := os.Stat(path); err != nil {
		t.Fatal("reserve was released with plenty of free space")
	}
	done()
	// Tight disk: released for the operation, then armed again afterwards.
	free = 0
	done = r.beginRecoverySpace()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("reserve still present while released: %v", err)
	}
	done()
	st, err = os.Stat(path)
	if err != nil || st.Size() != 4096 {
		t.Fatalf("reserve not rearmed: %v %v", st, err)
	}
}
