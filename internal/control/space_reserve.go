package control

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
)

const (
	// spaceReserveSize is kept as allocated blocks in control/.space-reserve while the disk has
	// room. On a full disk it is released only around operations that must still work (sign-in,
	// deleting a site, cleanup) and armed again afterwards, so ordinary writes keep failing
	// with disk_full while the way to free space stays open.
	spaceReserveSize = 512 << 10
	spaceReserveFile = ".space-reserve"
)

type spaceReserve struct {
	mu        sync.Mutex
	path      string
	size      int64
	released  bool
	active    int
	available func(string) (int64, error) // tests may replace defaultFreeDisk
}

func newSpaceReserve(dataDir string) *spaceReserve {
	r := &spaceReserve{path: filepath.Join(dataDir, "control", spaceReserveFile), size: spaceReserveSize, available: defaultFreeDisk}
	r.mu.Lock()
	r.armLocked()
	r.mu.Unlock()
	return r
}

// armLocked writes the reserve file up to size, stopping quietly when the disk is full.
// The file is written with real zero blocks (not truncated/sparse) so releasing it frees space.
func (r *spaceReserve) armLocked() {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	buf := make([]byte, 32<<10)
	var written int64
	for written < r.size {
		n := int64(len(buf))
		if remain := r.size - written; remain < n {
			n = remain
		}
		w, werr := f.Write(buf[:n])
		written += int64(w)
		if werr != nil {
			break
		}
	}
	_ = f.Close()
	if written == 0 {
		_ = os.Remove(r.path)
	}
}

// beginRecoverySpace releases the reserve when free space is below the reserve size and
// returns the function that arms it again. Concurrent operations share one released reserve;
// it is armed again only when the last of them finishes.
func (r *spaceReserve) beginRecoverySpace() func() {
	r.mu.Lock()
	if r.released {
		r.active++
		r.mu.Unlock()
		return r.finishRecoverySpace
	}
	info, err := os.Stat(r.path)
	if err != nil || info.Size() == 0 {
		r.mu.Unlock()
		return func() {}
	}
	avail := r.available
	if avail == nil {
		avail = defaultFreeDisk
	}
	free, ferr := avail(filepath.Dir(r.path))
	if ferr == nil && free >= r.size {
		r.mu.Unlock()
		return func() {}
	}
	if err := os.Remove(r.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.mu.Unlock()
		return func() {}
	}
	r.released = true
	r.active = 1
	r.mu.Unlock()
	return r.finishRecoverySpace
}

func (r *spaceReserve) finishRecoverySpace() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active--
	if r.active == 0 {
		r.released = false
		r.armLocked()
	}
}

func (s *Server) recoverySpace() func() {
	if s.reserve == nil {
		return func() {}
	}
	return s.reserve.beginRecoverySpace()
}

// withRecoverySpace wraps a handler that must keep working on a full disk.
func (s *Server) withRecoverySpace(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		done := s.recoverySpace()
		defer done()
		h(w, r)
	}
}

// withRecoverySpaceJob wraps a cleanup job the same way.
func (s *Server) withRecoverySpaceJob(h jobs.Handler) jobs.Handler {
	return func(ctx context.Context, payload json.RawMessage) error {
		done := s.recoverySpace()
		defer done()
		return h(ctx, payload)
	}
}
