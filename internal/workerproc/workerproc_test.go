package workerproc

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func init() {
	Main("echo", 1024, 128<<20, func(arg string, input []byte) ([]byte, error) {
		return append([]byte(arg+":"), input...), nil
	})
	Main("env", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		return []byte(strings.Join(os.Environ(), "\n")), nil
	})
	Main("fail", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		return nil, errors.New("bad input")
	})
	Main("panic", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		panic("boom")
	})
	Main("big", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		return bytes.Repeat([]byte("x"), 2000), nil
	})
	Main("sleep", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		time.Sleep(5 * time.Second)
		return []byte("late"), nil
	})
	Main("image", 1024, 640<<20, func(arg string, _ []byte) ([]byte, error) {
		if rest, ok := strings.CutPrefix(arg, "hold:"); ok {
			parts := strings.SplitN(rest, ":", 2)
			if len(parts) != 2 {
				return nil, errors.New("bad hold arg")
			}
			if err := os.WriteFile(parts[0], []byte("started"), 0o600); err != nil {
				return nil, err
			}
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(parts[1]); err == nil {
					return []byte("image"), nil
				}
				time.Sleep(10 * time.Millisecond)
			}
			return nil, errors.New("not released")
		}
		return []byte("image"), nil
	})
	Main("minify", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		return []byte("minify"), nil
	})
	Main("grow", 1024, 128<<20, func(string, []byte) ([]byte, error) {
		b := make([]byte, 256<<20)
		for i := 0; i < len(b); i += 4096 {
			b[i] = 1
		}
		return []byte("grown"), nil
	})
}

func TestWorkerRunsWithCleanEnvironment(t *testing.T) {
	t.Setenv("ZEROSTACK_TEST_SECRET", "do-not-pass-this-secret")
	req := Request{Mode: "echo", Arg: "a", Timeout: 5 * time.Second, InputLimit: 100, OutputLimit: 100, MemoryBytes: 128 << 20}
	out, err := Run(context.Background(), req, []byte("hello"))
	if err != nil || string(out) != "a:hello" {
		t.Fatalf("echo: %q %v", out, err)
	}
	envReq := Request{Mode: "env", Timeout: 5 * time.Second, OutputLimit: 4096, MemoryBytes: 128 << 20}
	env, err := Run(context.Background(), envReq, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(env), "do-not-pass-this-secret") || strings.Contains(string(env), "ZEROSTACK_TEST_SECRET") {
		t.Fatalf("secret leaked into worker environment:\n%s", env)
	}
}

func TestWorkerInputAndOutputLimits(t *testing.T) {
	req := Request{Mode: "echo", Arg: "a", Timeout: 5 * time.Second, InputLimit: 4, OutputLimit: 100, MemoryBytes: 128 << 20}
	if _, err := Run(context.Background(), req, []byte("12345")); !errors.Is(err, ErrInputTooLarge) {
		t.Fatalf("input limit: %v", err)
	}
	req = Request{Mode: "big", Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	if _, err := Run(context.Background(), req, nil); !errors.Is(err, ErrOutputTooLarge) {
		t.Fatalf("output limit: %v", err)
	}
}

func TestWorkerTimeout(t *testing.T) {
	req := Request{Mode: "sleep", Timeout: 100 * time.Millisecond, OutputLimit: 100, MemoryBytes: 128 << 20}
	start := time.Now()
	if _, err := Run(context.Background(), req, nil); !errors.Is(err, ErrTimeout) {
		t.Fatalf("timeout: %v", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("timeout took %v", d)
	}
}

func TestWorkerMemoryLimit(t *testing.T) {
	if runtime.GOOS != "linux" || raceBuild {
		t.Skip("the child memory limit is enforced on Linux in non-race builds")
	}
	req := Request{Mode: "grow", Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	if _, err := Run(context.Background(), req, nil); !errors.Is(err, ErrWorkerFailed) {
		t.Fatalf("a child exceeding its memory limit: %v", err)
	}
	// The parent is still alive and can start another worker.
	req = Request{Mode: "echo", Arg: "ok", Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	out, err := Run(context.Background(), req, []byte("!"))
	if err != nil || string(out) != "ok:!" {
		t.Fatalf("after limit: %q %v", out, err)
	}
}

func TestImageAndMinifySlotsAreIndependent(t *testing.T) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	release := filepath.Join(dir, "release")
	imageReq := Request{Mode: "image", Arg: "hold:" + started + ":" + release, Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 640 << 20}
	imageDone := make(chan error, 1)
	go func() {
		out, err := Run(context.Background(), imageReq, nil)
		if err == nil && string(out) != "image" {
			err = errors.New("unexpected image output")
		}
		imageDone <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("image worker did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	minifyReq := Request{Mode: "minify", Timeout: 2 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	out, err := Run(context.Background(), minifyReq, nil)
	if err != nil || string(out) != "minify" {
		t.Fatalf("minify while image held: %q %v", out, err)
	}
	if err := os.WriteFile(release, []byte("go"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := <-imageDone; err != nil {
		t.Fatalf("image: %v", err)
	}
}

func TestWorkerExitCodeIsReported(t *testing.T) {
	req := Request{Mode: "fail", Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	_, err := Run(context.Background(), req, nil)
	var exitErr *WorkerExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 || !errors.Is(err, ErrWorkerFailed) {
		t.Fatalf("exit error: %v (%+v)", err, exitErr)
	}
}

func TestWorkerPanicUsesCrashExitCode(t *testing.T) {
	req := Request{Mode: "panic", Timeout: 5 * time.Second, OutputLimit: 100, MemoryBytes: 128 << 20}
	_, err := Run(context.Background(), req, nil)
	var exitErr *WorkerExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 3 || !errors.Is(err, ErrWorkerFailed) {
		t.Fatalf("panic exit error: %v (%+v)", err, exitErr)
	}
	if !strings.Contains(exitErr.Stderr, "panic") {
		t.Fatalf("panic stderr: %q", exitErr.Stderr)
	}
}
