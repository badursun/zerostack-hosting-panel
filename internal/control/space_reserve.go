package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sync"

	"github.com/badursun/zerostack-hosting-panel/internal/jobs"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
)

const (
	// spaceReserveMin is kept as allocated blocks in control/.space-reserve while the disk has
	// room. On a full disk it is released only around operations that must still work (sign-in,
	// deleting a site, cleanup) and armed again afterwards, so ordinary writes keep failing
	// with disk_full while the way to free space stays open.
	spaceReserveMin = 512 << 10
	// spaceReserveWAL leaves room for SQLite WAL frames and atomic manifest rewrites.
	spaceReserveWAL = 1 << 20
	// spaceReserveMax bounds the space kept aside on installations with very many sites.
	spaceReserveMax  = 32 << 20
	spaceReserveFile = ".space-reserve"
)

// reserveTarget sizes the reserve from the current manifest: deleting a site writes a new
// manifest atomically (old + temporary copy) while the database also grows its WAL.
func reserveTarget(dataDir string) int64 {
	var manifestSize int64
	if st, err := os.Stat(filepath.Join(dataDir, "content", manifest.FileName)); err == nil {
		manifestSize = st.Size()
	}
	target := 2*manifestSize + spaceReserveWAL
	if target < int64(spaceReserveMin) {
		target = spaceReserveMin
	}
	if target > int64(spaceReserveMax) {
		target = spaceReserveMax
	}
	return target
}

type spaceReserve struct {
	mu        sync.Mutex
	path      string
	size      int64
	target    func() int64
	released  bool
	active    int
	available func(string) (int64, error) // tests may replace defaultFreeDisk
}

func newSpaceReserve(dataDir string) *spaceReserve {
	r := &spaceReserve{path: filepath.Join(dataDir, "control", spaceReserveFile),
		target: func() int64 { return reserveTarget(dataDir) }, available: defaultFreeDisk}
	r.mu.Lock()
	r.adjustLocked()
	r.mu.Unlock()
	return r
}

// adjust resizes the reserve to the current manifest target when it is not currently released.
func (r *spaceReserve) adjust() {
	r.mu.Lock()
	r.adjustLocked()
	r.mu.Unlock()
}

// adjustLocked grows or shrinks the reserve file with real zero blocks (not sparse files) so
// releasing it frees space. If the disk has no room to grow, it keeps whatever was allocated.
func (r *spaceReserve) adjustLocked() {
	if r.released {
		return
	}
	target := int64(spaceReserveMin)
	if r.target != nil {
		target = r.target()
	}
	if target < 0 {
		target = 0
	}
	r.size = target
	if info, err := os.Lstat(r.path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	size := int64(0)
	if info, err := f.Stat(); err == nil {
		size = info.Size()
	}
	if size == target {
		_ = f.Close()
		return
	}
	if size > target {
		if err := f.Truncate(target); err == nil {
			_ = f.Sync()
		}
		_ = f.Close()
		return
	}
	if _, err := f.Seek(size, io.SeekStart); err != nil {
		_ = f.Close()
		return
	}
	buf := make([]byte, 32<<10)
	for size < target {
		n := int64(len(buf))
		if remain := target - size; remain < n {
			n = remain
		}
		w, werr := f.Write(buf[:n])
		size += int64(w)
		if werr != nil {
			break
		}
	}
	_ = f.Close()
	if size == 0 {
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
	r.adjustLocked()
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
		r.adjustLocked()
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
