// Package workerproc runs content processing in a child process of the same binary. A malformed
// input can exhaust the stack or the memory of the child without taking the control process down;
// the caller only sees an error for that item.
package workerproc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	envMode = "ZEROSTACK_INTERNAL_WORKER"
	envArg  = "ZEROSTACK_INTERNAL_WORKER_ARG"

	maxWorkerStack = 64 << 20
	maxStderr      = 4 << 10
)

// Errors reported by Run. Callers map them to their own skip reasons.
var (
	ErrInputTooLarge  = errors.New("worker: input too large")
	ErrOutputTooLarge = errors.New("worker: output too large")
	ErrTimeout        = errors.New("worker: timed out")
	ErrWorkerFailed   = errors.New("worker: failed")
)

// WorkerExitError reports a child process that exited with a status other than zero. A handler
// that returns an ordinary error exits with status 1, a recovered panic with 3, and a crash or
// resource limit usually with 2 or a negative code for a signal.
type WorkerExitError struct {
	Code   int
	Stderr string
}

func (e *WorkerExitError) Error() string {
	if e.Stderr != "" {
		return fmt.Sprintf("%s: exit status %d: %s", ErrWorkerFailed, e.Code, e.Stderr)
	}
	return fmt.Sprintf("%s: exit status %d", ErrWorkerFailed, e.Code)
}

func (e *WorkerExitError) Unwrap() error { return ErrWorkerFailed }

// Handler processes one item in the child process. arg is the small routing value passed in the
// child's environment; input is stdin.
type Handler func(arg string, input []byte) ([]byte, error)

// Request describes one child invocation.
type Request struct {
	Mode        string
	Arg         string
	Timeout     time.Duration
	InputLimit  int
	OutputLimit int
	MemoryBytes int64
}

// Main runs handler and exits when this process was started with the worker environment for mode.
// A normal start returns without touching anything.
func Main(mode string, inputLimit int, memoryBytes int64, handler Handler) {
	if os.Getenv(envMode) != mode {
		return
	}
	if memoryBytes > 0 {
		debug.SetMaxStack(maxWorkerStack)
		if !raceBuild {
			debug.SetMemoryLimit(memoryBytes * 4 / 5)
			if err := applyMemoryLimit(memoryBytes); err != nil {
				fmt.Fprintf(os.Stderr, "worker: cannot set memory limit: %v\n", err)
				os.Exit(2)
			}
		}
	}
	var r io.Reader = os.Stdin
	if inputLimit > 0 {
		r = io.LimitReader(os.Stdin, int64(inputLimit)+1)
	}
	input, err := io.ReadAll(r)
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker: read input: %v\n", err)
		os.Exit(2)
	}
	if inputLimit > 0 && len(input) > inputLimit {
		fmt.Fprintln(os.Stderr, ErrInputTooLarge)
		os.Exit(2)
	}
	out, err := callHandler(handler, os.Getenv(envArg), input)
	if err != nil {
		fmt.Fprintf(os.Stderr, "worker: %v\n", err)
		var pf *panicFailure
		if errors.As(err, &pf) {
			os.Exit(3)
		}
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		fmt.Fprintf(os.Stderr, "worker: write output: %v\n", err)
		os.Exit(2)
	}
	os.Exit(0)
}

type panicFailure struct{ value any }

func (p *panicFailure) Error() string { return fmt.Sprintf("panic: %v", p.value) }

func callHandler(handler Handler, arg string, input []byte) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			out, err = nil, &panicFailure{value: r}
		}
	}()
	return handler(arg, input)
}

// Admission controls how many workers of each kind run together and how much worker memory they
// may reserve in total. Minification stays independent from image conversion: one minification
// worker fits beside an image worker, and two fit when no image worker runs.
const workerMemoryBudget = 896 << 20

type admission struct {
	mu      sync.Mutex
	active  map[string]int
	usedMem int64
	notify  chan struct{}
}

var admit = newAdmission()

func newAdmission() *admission {
	return &admission{active: map[string]int{}, notify: make(chan struct{})}
}

var (
	modeMu     sync.Mutex
	modeLimits = map[string]int{}
)

// Configure sets how many workers of one job kind may run together. The worker memory requested
// in Request.MemoryBytes is also charged against the shared worker memory budget. Modes that do
// not call Configure run one at a time.
func Configure(mode string, maxConcurrent int) {
	if maxConcurrent < 1 {
		maxConcurrent = 1
	}
	modeMu.Lock()
	modeLimits[mode] = maxConcurrent
	modeMu.Unlock()
}

func maxWorkers(mode string) int {
	modeMu.Lock()
	if n := modeLimits[mode]; n > 0 {
		modeMu.Unlock()
		return n
	}
	modeMu.Unlock()
	if mode == "minify" {
		return 2
	}
	return 1
}

func (a *admission) acquire(ctx context.Context, mode string, memory int64) error {
	if memory < 0 {
		memory = 0
	}
	limit := maxWorkers(mode)
	for {
		a.mu.Lock()
		if a.active[mode] < limit && a.usedMem+memory <= workerMemoryBudget {
			a.active[mode]++
			a.usedMem += memory
			a.mu.Unlock()
			return nil
		}
		ch := a.notify
		a.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}

func (a *admission) release(mode string, memory int64) {
	if memory < 0 {
		memory = 0
	}
	a.mu.Lock()
	a.active[mode]--
	a.usedMem -= memory
	close(a.notify)
	a.notify = make(chan struct{})
	a.mu.Unlock()
}

// Run starts the current binary as a worker with a clean environment and returns its stdout.
func Run(ctx context.Context, req Request, input []byte) ([]byte, error) {
	if req.InputLimit > 0 && len(input) > req.InputLimit {
		return nil, ErrInputTooLarge
	}
	if req.Timeout <= 0 {
		req.Timeout = 30 * time.Second
	}
	if err := admit.acquire(ctx, req.Mode, req.MemoryBytes); err != nil {
		return nil, err
	}
	defer admit.release(req.Mode, req.MemoryBytes)
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrWorkerFailed, err)
	}
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe)
	env := []string{envMode + "=" + req.Mode, envArg + "=" + req.Arg}
	if req.MemoryBytes > 0 && !raceBuild {
		env = append(env, "GOMEMLIMIT="+strconv.FormatInt(req.MemoryBytes*4/5, 10))
	}
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(input)
	out := &capBuffer{max: req.OutputLimit, cancel: cancel}
	errBuf := &capBuffer{max: maxStderr}
	cmd.Stdout = out
	cmd.Stderr = errBuf
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	if out.overflow {
		return nil, ErrOutputTooLarge
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrTimeout
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return nil, &WorkerExitError{Code: exitErr.ExitCode(), Stderr: strings.TrimSpace(errBuf.String())}
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return nil, fmt.Errorf("%w: %v: %s", ErrWorkerFailed, err, msg)
		}
		return nil, fmt.Errorf("%w: %v", ErrWorkerFailed, err)
	}
	return out.Bytes(), nil
}

type capBuffer struct {
	buf      bytes.Buffer
	max      int
	overflow bool
	cancel   context.CancelFunc
}

func (b *capBuffer) Write(p []byte) (int, error) {
	if b.max > 0 && b.buf.Len()+len(p) > b.max {
		if !b.overflow {
			b.overflow = true
			if b.cancel != nil {
				b.cancel()
			}
		}
		return len(p), nil
	}
	return b.buf.Write(p)
}

func (b *capBuffer) Bytes() []byte  { return b.buf.Bytes() }
func (b *capBuffer) String() string { return b.buf.String() }
