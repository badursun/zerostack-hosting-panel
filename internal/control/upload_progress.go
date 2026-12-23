package control

import (
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// uploadProgressTTL is how long a finished progress entry is kept for a late poll.
var uploadProgressTTL = 30 * time.Second

var uploadProgressID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type uploadProgressEntry struct {
	done, total int
	running     bool
	expiresAt   time.Time
}

type uploadProgressView struct {
	Done    int  `json:"done"`
	Total   int  `json:"total"`
	Running bool `json:"running"`
}

type uploadProgressStore struct {
	mu    sync.Mutex
	items map[string]*uploadProgressEntry
}

func (s *uploadProgressStore) start(id string) (*uploadProgressEntry, publish.Progress) {
	e := &uploadProgressEntry{running: true}
	s.mu.Lock()
	if s.items == nil {
		s.items = map[string]*uploadProgressEntry{}
	}
	s.items[id] = e
	s.mu.Unlock()
	progress := func(done, total int) {
		s.mu.Lock()
		if s.items[id] == e {
			e.done, e.total = done, total
		}
		s.mu.Unlock()
	}
	return e, progress
}

func (s *uploadProgressStore) finish(id string, e *uploadProgressEntry) {
	s.mu.Lock()
	if s.items[id] != e {
		s.mu.Unlock()
		return
	}
	e.running = false
	e.expiresAt = time.Now().Add(uploadProgressTTL)
	s.mu.Unlock()
	time.AfterFunc(uploadProgressTTL, func() {
		s.mu.Lock()
		if s.items[id] == e {
			delete(s.items, id)
		}
		s.mu.Unlock()
	})
}

func (s *uploadProgressStore) get(id string) (uploadProgressView, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.items[id]
	if e == nil {
		return uploadProgressView{}, false
	}
	if !e.running && !e.expiresAt.IsZero() && time.Now().After(e.expiresAt) {
		delete(s.items, id)
		return uploadProgressView{}, false
	}
	return uploadProgressView{Done: e.done, Total: e.total, Running: e.running}, true
}

// beginUploadProgress registers the optional X-Progress-Id header for a ZIP create or
// replace request. The returned finish function must always be called (success, error or
// cancellation); a missing or malformed id simply disables progress reporting.
func (s *Server) beginUploadProgress(r *http.Request) (finish func(), onProgress publish.Progress) {
	id := strings.TrimSpace(r.Header.Get("X-Progress-Id"))
	if !uploadProgressID.MatchString(id) {
		return func() {}, nil
	}
	entry, progress := s.progress.start(id)
	return func() { s.progress.finish(id, entry) }, progress
}

func (s *Server) uploadProgress(w http.ResponseWriter, r *http.Request) {
	v, ok := s.progress.get(r.PathValue("id"))
	if !ok {
		writeError(w, http.StatusNotFound, "request.not_found", nil)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// testOnlyHoldHeader lets the browser tests pause a new site's publish. It is honoured only when
// ZEROSTACK_TEST_HOLDS is set, which configuration refuses outside development mode; without it
// the header is ignored. After the first file is stored the request waits until its client goes
// away or testOnlyHoldLimit passes, so a cancel arrives during publishing every time instead of
// racing the end of a fast publish.
const testOnlyHoldHeader = "X-Zerostack-Test-Hold"

var testOnlyHoldLimit = 10 * time.Second

func (s *Server) testOnlyPublishHold(r *http.Request, next publish.Progress) publish.Progress {
	if !s.cfg.TestHolds || r.Header.Get(testOnlyHoldHeader) != "publish" {
		return next
	}
	var once sync.Once
	return func(done, total int) {
		if next != nil {
			next(done, total)
		}
		if done < 1 {
			return
		}
		once.Do(func() {
			t := time.NewTimer(testOnlyHoldLimit)
			defer t.Stop()
			select {
			case <-r.Context().Done():
			case <-t.C:
			}
		})
	}
}
