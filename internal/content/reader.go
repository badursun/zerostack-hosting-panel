package content

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
)

// Reader opens content through os.Root handles, so nothing outside the content directory can
// be reached even if the store were tampered with. Objects, derivatives and indexes must be
// regular files; a symlink in their place is refused like a size mismatch. Hard links are fine:
// backup tools make them, and refusing them would take every site offline.
// Handles to each site's objects/ and derived/ directories are cached: serving a file then
// costs a single openat of the final name instead of a walk through every directory.
type Reader struct {
	root *os.Root
	dirs sync.Map // "sites/<id>/objects" → *os.Root
}

// OpenReader opens the content root directory.
func OpenReader(dir string) (*Reader, error) {
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	return &Reader{root: r}, nil
}

// Close releases every handle.
func (r *Reader) Close() error {
	r.dirs.Range(func(k, v any) bool {
		v.(*os.Root).Close()
		r.dirs.Delete(k)
		return true
	})
	return r.root.Close()
}

func (r *Reader) dir(rel string) (*os.Root, error) {
	if d, ok := r.dirs.Load(rel); ok {
		return d.(*os.Root), nil
	}
	d, err := r.root.OpenRoot(rel)
	if err != nil {
		return nil, err
	}
	if prev, loaded := r.dirs.LoadOrStore(rel, d); loaded {
		d.Close()
		return prev.(*os.Root), nil
	}
	return d, nil
}

// openNoFollow opens name inside d only when the final component is not a symbolic link.
// os.Root follows symlinks that stay inside the root (even with O_NOFOLLOW in the flags),
// so the link itself is rejected before opening. A symlink where an object/derivative/index
// must be is reported as ErrMismatch.
func openNoFollow(d *os.Root, name string) (*os.File, error) {
	st, err := d.Lstat(name)
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, ErrMismatch
	}
	return d.Open(name)
}

// openIn opens name inside the cached directory rel. A stale handle (directory deleted and
// recreated) is dropped and the open retried once.
func (r *Reader) openIn(rel, name string, size int64) (*os.File, error) {
	for attempt := 0; ; attempt++ {
		d, err := r.dir(rel)
		if err != nil {
			return nil, err
		}
		f, err := openNoFollow(d, name)
		if err != nil {
			if errors.Is(err, ErrMismatch) {
				return nil, err
			}
			if attempt == 0 && errors.Is(err, fs.ErrNotExist) {
				if old, ok := r.dirs.LoadAndDelete(rel); ok {
					old.(*os.Root).Close()
				}
				continue
			}
			return nil, err
		}
		return checkFile(f, rel+"/"+name, size)
	}
}

// LoadIndex reads and validates one index generation.
func (r *Reader) LoadIndex(site string, generation int64) (*Index, error) {
	if !ValidSiteID(site) || generation <= 0 {
		return nil, fmt.Errorf("invalid site %q or generation %d", site, generation)
	}
	f, err := openNoFollow(r.root, IndexPath(site, generation))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 256<<20))
	if err != nil {
		return nil, err
	}
	return ParseIndex(b, site, generation)
}

// LoadDraft reads and validates a draft's index (ADR-0028). It returns the file's size and
// modification time so a caller can tell when the draft changed.
func (r *Reader) LoadDraft(site, draft string) (*Index, int64, int64, error) {
	if !ValidSiteID(site) || !ValidDraftID(draft) {
		return nil, 0, 0, fmt.Errorf("invalid site %q or draft %q", site, draft)
	}
	f, err := openNoFollow(r.root, DraftPath(site, draft))
	if err != nil {
		return nil, 0, 0, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, 0, 0, err
	}
	b, err := io.ReadAll(io.LimitReader(f, 256<<20))
	if err != nil {
		return nil, 0, 0, err
	}
	var head struct {
		Generation int64 `json:"generation"`
	}
	if err := json.Unmarshal(b, &head); err != nil || head.Generation <= 0 {
		return nil, 0, 0, fmt.Errorf("draft %s/%s: no base generation", site, draft)
	}
	ix, err := ParseIndex(b, site, head.Generation)
	return ix, st.Size(), st.ModTime().UnixNano(), err
}

// DraftStamp returns a draft index file's size and modification time, or an error when it is gone.
func (r *Reader) DraftStamp(site, draft string) (int64, int64, error) {
	if !ValidSiteID(site) || !ValidDraftID(draft) {
		return 0, 0, fmt.Errorf("invalid site %q or draft %q", site, draft)
	}
	st, err := r.root.Lstat(DraftPath(site, draft))
	if err != nil {
		return 0, 0, err
	}
	if !st.Mode().IsRegular() {
		return 0, 0, ErrMismatch
	}
	return st.Size(), st.ModTime().UnixNano(), nil
}

// ErrMismatch means a file on disk does not match its index entry.
var ErrMismatch = errors.New("content does not match index")

func checkFile(f *os.File, rel string, size int64) (*os.File, error) {
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	// A negative size means "do not check": derived files are shared by generations
	// and Optimize may replace them at a different brotli quality (and size).
	if !st.Mode().IsRegular() || (size >= 0 && st.Size() != size) {
		f.Close()
		return nil, fmt.Errorf("%s: %w", rel, ErrMismatch)
	}
	return f, nil
}

// OpenObject opens the identity bytes of an entry.
func (r *Reader) OpenObject(site string, e *Entry) (*os.File, error) {
	if !ValidSiteID(site) || !ValidHash(e.SHA256) {
		return nil, fs.ErrInvalid
	}
	return r.openIn(SiteDir(site)+"/objects", e.SHA256, e.Size)
}

// OpenDerived opens an encoded representation of an entry. The size recorded in the index
// is not enforced: the same derived file can be recompressed by Optimize (a different
// quality and size) while older generations and rollbacks still reference it. Callers that
// need the representation length take it from the opened file.
func (r *Reader) OpenDerived(site string, e *Entry, enc string) (*os.File, error) {
	if _, ok := e.Enc[enc]; !ok {
		return nil, os.ErrNotExist
	}
	if !ValidSiteID(site) || !ValidHash(e.SHA256) {
		return nil, fs.ErrInvalid
	}
	return r.openIn(SiteDir(site)+"/derived", e.SHA256+DerivedSuffix[enc], -1)
}

// OpenServed opens the bytes origin sends: the derived serve object when one is named, the
// source object otherwise.
func (r *Reader) OpenServed(site string, e *Entry) (*os.File, error) {
	if e.Serve == nil {
		return r.OpenObject(site, e)
	}
	if !ValidSiteID(site) || !ValidHash(e.Serve.SHA256) {
		return nil, fs.ErrInvalid
	}
	return r.openIn(SiteDir(site)+"/objects", e.Serve.SHA256, e.Serve.Size)
}

// OpenServedDerived opens an encoded representation of the served object. The recorded size is
// not enforced for the same reason as OpenDerived (Optimize may recompress a shared object).
func (r *Reader) OpenServedDerived(site string, e *Entry, enc string) (*os.File, error) {
	if e.Serve == nil {
		return r.OpenDerived(site, e, enc)
	}
	if _, ok := e.Serve.Enc[enc]; !ok {
		return nil, os.ErrNotExist
	}
	if !ValidSiteID(site) || !ValidHash(e.Serve.SHA256) {
		return nil, fs.ErrInvalid
	}
	return r.openIn(SiteDir(site)+"/derived", e.Serve.SHA256+DerivedSuffix[enc], -1)
}
