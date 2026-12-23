package gitsrc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path/filepath"
	"syscall"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/workerproc"
)

const (
	workerMode = "git-clone"
	// cloneWorkerMemory bounds a clone's child process. Unpacking objects can need far more
	// memory than the transfer: a few kilobytes of deltas can describe hundreds of megabytes.
	// When the child hits the limit only that deploy fails; the panel stays up.
	cloneWorkerMemory = 512 << 20
	cloneTimeout      = 10 * time.Minute
	// diskCheckEvery is how often a clone's folder is measured; diskSlack covers the index and
	// the references written beside the received objects.
	diskCheckEvery = 25 * time.Millisecond
	diskSlack      = 8 << 20
)

// cloneInWorker runs clones in a child process; UseTestTLS switches tests to the calling
// process, where their test certificates are installed.
var cloneInWorker = true

type workerRequest struct {
	Source       Source   `json:"source"`
	Dir          string   `json:"dir"`
	PrivPEM      []byte   `json:"priv_pem,omitempty"`
	KnownHostKey string   `json:"known_host_key,omitempty"`
	Account      *Account `json:"account,omitempty"`
	MaxBytes     int64    `json:"max_bytes"`
	// Set only by UseTestWorker: a test server's certificate and any address.
	TestRoot     []byte `json:"test_root,omitempty"`
	TestAllowAny bool   `json:"test_allow_any,omitempty"`
}

// testWorker is set by UseTestWorker (tests only).
var testWorker struct {
	root []byte
	on   bool
}

type workerReply struct {
	Result Result `json:"result"`
	Code   string `json:"code,omitempty"` // a gitsrc error code, "disk_full" or ""
}

func init() {
	workerproc.Configure(workerMode, 1)
	workerproc.Main(workerMode, 1<<20, cloneWorkerMemory, func(_ string, input []byte) ([]byte, error) {
		var req workerRequest
		if err := json.Unmarshal(input, &req); err != nil {
			return nil, err
		}
		if req.TestAllowAny {
			Allow = func(netip.Addr) bool { return true }
		}
		if len(req.TestRoot) > 0 {
			cert, err := x509.ParseCertificate(req.TestRoot)
			if err != nil {
				return nil, err
			}
			pool := x509.NewCertPool()
			pool.AddCert(cert)
			installHTTPS(&tls.Config{RootCAs: pool})
		}
		res, err := clone(context.Background(), req.Source, req.Dir, req.PrivPEM, req.KnownHostKey, req.Account, req.MaxBytes)
		reply := workerReply{Result: res}
		var ge *Error
		switch {
		case err == nil:
		case diskfull.IsFull(err):
			reply.Code = "disk_full"
		case errors.As(err, &ge):
			reply.Code = ge.Code
		default:
			reply.Code = ErrClone.Code
		}
		return json.Marshal(reply)
	})
}

// cloneIsolated runs clone in a child process with its own memory limit. A child that runs out
// of memory, crashes or times out is a failed clone (source.too_large when it hit a limit).
func cloneIsolated(ctx context.Context, src Source, dir string, privPEM []byte, knownHostKey string, acct *Account, maxBytes int64) (Result, error) {
	if !cloneInWorker {
		return clone(ctx, src, dir, privPEM, knownHostKey, acct, maxBytes)
	}
	input, err := json.Marshal(workerRequest{Source: src, Dir: dir, PrivPEM: privPEM, KnownHostKey: knownHostKey, Account: acct, MaxBytes: maxBytes,
		TestRoot: testWorker.root, TestAllowAny: testWorker.on})
	if err != nil {
		return Result{}, err
	}
	out, err := workerproc.Run(ctx, workerproc.Request{
		Mode: workerMode, Timeout: cloneTimeout + 30*time.Second, InputLimit: 1 << 20, OutputLimit: 64 << 10, MemoryBytes: cloneWorkerMemory,
	}, input)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		var exit *workerproc.WorkerExitError
		if errors.As(err, &exit) || errors.Is(err, workerproc.ErrTimeout) {
			// Out of memory or time: the repository is larger than this installation unpacks.
			return Result{}, ErrTooLarge
		}
		return Result{}, ErrClone
	}
	var reply workerReply
	if err := json.Unmarshal(out, &reply); err != nil {
		return Result{}, ErrClone
	}
	switch reply.Code {
	case "":
		return reply.Result, nil
	case "disk_full":
		return reply.Result, fmt.Errorf("git clone: %w", syscall.ENOSPC)
	}
	for _, e := range []*Error{ErrTooLarge, ErrClone, ErrAuth, ErrNotFound, ErrForbidden, ErrHostKey, ErrRepo, ErrSymlink} {
		if e.Code == reply.Code {
			return reply.Result, e
		}
	}
	return reply.Result, &Error{reply.Code}
}

// UseTestWorker runs clones in the child process against a test server with the given
// certificate (DER), allowing any address there (tests only).
func UseTestWorker(certDER []byte) (restore func()) {
	prev, prevIn := testWorker, cloneInWorker
	testWorker.root, testWorker.on, cloneInWorker = certDER, true, true
	return func() { testWorker, cloneInWorker = prev, prevIn }
}

// watchDisk cancels the clone once its received objects take more than maxBytes (plus room for
// the index). It bounds what any transport writes, SSH included, before the tree is checked.
// Only the objects folder is measured: during a clone without checkout it holds the growing
// pack and at most a few other files, so a measurement is a handful of Lstat calls.
func watchDisk(ctx context.Context, dir string, maxBytes int64, cancel context.CancelCauseFunc) {
	t := time.NewTicker(diskCheckEvery)
	defer t.Stop()
	objects := filepath.Join(dir, ".git", "objects")
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if total, _ := folderBytes(objects); total > maxBytes+diskSlack {
			cancel(ErrTooLarge)
			return
		}
	}
}

// folderBytes sums the sizes of the files below dir and counts the entries it looked at.
func folderBytes(dir string) (total int64, entries int) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		entries++
		if !d.IsDir() {
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total, entries
}
