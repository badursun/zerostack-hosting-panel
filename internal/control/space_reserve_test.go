package control

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSpaceReserveReleasesAndRearmsWhenDiskIsTight(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), spaceReserveFile)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	free := int64(100 << 20)
	r := &spaceReserve{path: path, target: func() int64 { return 4096 }, available: func(string) (int64, error) { return free, nil }}
	r.mu.Lock()
	r.adjustLocked()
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

func TestReserveTargetFollowsManifestSize(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "control"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dataDir, "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := reserveTarget(dataDir); got != spaceReserveWAL {
		t.Fatalf("empty installation target %d, want %d", got, spaceReserveWAL)
	}
	manifestPath := filepath.Join(dataDir, "content", "manifest.json")
	if err := os.WriteFile(manifestPath, make([]byte, 700<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	want := int64(2*(700<<10) + spaceReserveWAL)
	if got := reserveTarget(dataDir); got != want {
		t.Fatalf("target %d, want %d", got, want)
	}
	// The reserve grows after a manifest change and is released by a recovery operation.
	r := newSpaceReserve(dataDir)
	if r.size != want {
		t.Fatalf("reserve size %d, want %d", r.size, want)
	}
	free := int64(0)
	r.available = func(string) (int64, error) { return free, nil }
	done := r.beginRecoverySpace()
	if _, err := os.Stat(r.path); !os.IsNotExist(err) {
		t.Fatalf("reserve not released: %v", err)
	}
	done()
	st, err := os.Stat(r.path)
	if err != nil || st.Size() != want {
		t.Fatalf("reserve not rearmed to target: %v %v", st, err)
	}
	if err := os.WriteFile(manifestPath, make([]byte, 10_000<<10), 0o644); err != nil {
		t.Fatal(err)
	}
	r.adjust()
	want = int64(2*(10_000<<10) + spaceReserveWAL)
	if want > spaceReserveMax {
		want = spaceReserveMax
	}
	if st, err := os.Stat(r.path); err != nil || st.Size() != want {
		t.Fatalf("reserve not adjusted to manifest: %v %v want %d", st, err, want)
	}
}
