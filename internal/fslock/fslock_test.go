package fslock

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestHelperHoldSharedLock is run in a child process by TestSharedLockAcrossProcesses.
func TestHelperHoldSharedLock(t *testing.T) {
	dir := os.Getenv("ZSLOCK_HELPER_DIR")
	if dir == "" {
		t.Skip("helper process only")
	}
	lock, err := LockShared(dir)
	if err != nil {
		t.Fatal(err)
	}
	_ = lock
	_, _ = os.Stdout.WriteString("locked\n")
	for {
		time.Sleep(time.Hour)
	}
}

func TestSharedLockAcrossProcesses(t *testing.T) {
	if !Supported {
		t.Skip("advisory file locks are not supported on this platform")
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldSharedLock$")
	cmd.Env = append(os.Environ(), "ZSLOCK_HELPER_DIR="+dir)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("helper did not lock: %q %v", line, err)
	}
	// While the other process holds the shared lock, cleanup must not get the exclusive lock.
	if lock, ok, err := TryExclusivePath(dir); err != nil || ok {
		if ok {
			_ = lock.Close()
		}
		t.Fatalf("exclusive lock acquired while shared lock was held: ok=%v err=%v", ok, err)
	}
	// Killing the holder releases its lock; then exclusive access succeeds.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	deadline := time.Now().Add(3 * time.Second)
	for {
		lock, ok, err := TryExclusivePath(dir)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			// A second exclusive attempt from another open file description is refused.
			if _, ok2, err := TryExclusivePath(dir); err != nil || ok2 {
				t.Fatalf("second exclusive lock acquired: ok=%v err=%v", ok2, err)
			}
			_ = lock.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("exclusive lock not released after holder died")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := LockShared(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("shared lock on a missing path succeeded")
	}
}
