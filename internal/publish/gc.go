package publish

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
)

// GCStats reports what garbage collection removed.
type GCStats struct {
	Indexes, Objects, Derived, Sites int
}

// GC removes index generations, objects and derivatives that the current generation no longer
// references and that are older than grace (so responses still streaming an old generation
// finish), plus the content of deleted sites. pinned can protect extra generations
// (e.g. a backup in progress); it may be nil.
func (p *Publisher) GC(ctx context.Context, grace time.Duration, pinned func(site string) []int64) (GCStats, error) {
	var st GCStats
	entries, err := os.ReadDir(filepath.Join(p.contentDir, "sites"))
	if err != nil {
		return st, err
	}
	cutoff := p.now().Add(-grace)
	for _, d := range entries {
		if ctx.Err() != nil {
			return st, ctx.Err()
		}
		id := d.Name()
		// The logos of holding pages are kept beside the sites, but belong to none.
		if !d.IsDir() || !content.ValidSiteID(id) || id == holding.StoreSite {
			continue
		}
		var gen int64
		var deletedAt *int64
		err := p.db.W.QueryRowContext(ctx, `SELECT current_generation, deleted_at FROM sites WHERE id = ?`, id).Scan(&gen, &deletedAt)
		if err != nil {
			// Unknown directory: probably a site whose creation failed. Remove it once old.
			if info, ierr := d.Info(); ierr == nil && info.ModTime().Before(cutoff) && !p.creating(id) {
				if os.RemoveAll(filepath.Join(p.contentDir, "sites", id)) == nil {
					st.Sites++
				}
			}
			continue
		}
		if deletedAt != nil {
			if time.UnixMilli(*deletedAt).Before(cutoff) {
				unlock := p.lock(id)
				// A restore may have brought the site back while this waited for the lock.
				var stillDeleted *int64
				err := p.db.W.QueryRowContext(ctx, `SELECT deleted_at FROM sites WHERE id = ?`, id).Scan(&stillDeleted)
				if err == nil && stillDeleted != nil && time.UnixMilli(*stillDeleted).Before(cutoff) {
					if os.RemoveAll(filepath.Join(p.contentDir, "sites", id)) == nil {
						st.Sites++
					}
				}
				unlock()
			}
			continue
		}
		s, err := p.gcSite(ctx, id, gen, cutoff, pinned)
		if err != nil {
			return st, err
		}
		st.Indexes += s.Indexes
		st.Objects += s.Objects
		st.Derived += s.Derived
	}
	return st, nil
}

// creating reports whether a site's lock is held (a creation in progress has no DB row yet).
func (p *Publisher) creating(id string) bool {
	m, ok := p.locks.Load(id)
	if !ok {
		return false
	}
	type tryLocker interface{ TryLock() bool }
	l := m.(tryLocker)
	if l.TryLock() {
		m.(interface{ Unlock() }).Unlock()
		return false
	}
	return true
}

func (p *Publisher) gcSite(ctx context.Context, id string, current int64, cutoff time.Time, pinned func(string) []int64) (GCStats, error) {
	unlock := p.lock(id)
	defer unlock()
	return p.gcSiteLocked(ctx, id, current, cutoff, pinned)
}

// gcSiteLocked is gcSite for callers that already hold the site's write lock.
func (p *Publisher) gcSiteLocked(ctx context.Context, id string, current int64, cutoff time.Time, pinned func(string) []int64) (GCStats, error) {
	var st GCStats
	root := filepath.Join(p.contentDir, "sites", id)
	keepGens := map[int64]bool{current: true}
	// The release catalog keeps the newest releases for rollback (ADR-0009).
	retained, err := p.retainedGenerations(ctx, id)
	if err != nil {
		return st, err
	}
	for _, g := range retained {
		keepGens[g] = true
	}
	if pinned != nil {
		for _, g := range pinned(id) {
			keepGens[g] = true
		}
	}
	// Recent generations stay too: origin may still be serving them.
	idxDir := filepath.Join(root, "index")
	idxEntries, err := os.ReadDir(idxDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return st, err
	}
	for _, e := range idxEntries {
		g, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".json"), 10, 64)
		if err != nil {
			continue
		}
		if info, err := e.Info(); err == nil && !info.ModTime().Before(cutoff) {
			keepGens[g] = true
		}
	}
	// An open draft keeps the release it started from (its change list compares with it) and
	// every object its own index names, uploads included (ADR-0028).
	drafts, err := p.openDrafts(ctx, id)
	if err != nil {
		return st, err
	}
	for _, base := range drafts {
		keepGens[base] = true
	}
	referenced := map[string]bool{}
	// Files given to an agent session stay until the session is deleted.
	uploads, err := p.uploadObjects(ctx, id)
	if err != nil {
		return st, err
	}
	for _, h := range uploads {
		referenced[h] = true
	}
	draftDir := filepath.Join(root, "drafts")
	draftEntries, err := os.ReadDir(draftDir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return st, err
	}
	for _, e := range draftEntries {
		did := strings.TrimSuffix(e.Name(), ".json")
		base, open := drafts[did]
		if !open {
			// Left by a draft that is gone, or by a crash before its row was written.
			if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
				os.Remove(filepath.Join(draftDir, e.Name()))
			}
			continue
		}
		ix, err := p.store.ReadDraft(id, did, base)
		if err != nil {
			return st, err // never collect without knowing what an open draft uses
		}
		for _, f := range ix.Files {
			referenced[f.SHA256] = true
			if f.Serve != nil {
				referenced[f.Serve.SHA256] = true
			}
		}
	}
	for g := range keepGens {
		b, err := os.ReadFile(filepath.Join(idxDir, strconv.FormatInt(g, 10)+".json"))
		if err != nil {
			if g == current && current > 0 {
				return st, err // never collect without the live index
			}
			continue
		}
		ix, err := content.ParseIndex(b, id, g)
		if err != nil {
			return st, err
		}
		for _, f := range ix.Files {
			referenced[f.SHA256] = true
			if f.Serve != nil {
				referenced[f.Serve.SHA256] = true
			}
		}
	}
	for _, e := range idxEntries {
		g, err := strconv.ParseInt(strings.TrimSuffix(e.Name(), ".json"), 10, 64)
		if err == nil && !keepGens[g] && os.Remove(filepath.Join(idxDir, e.Name())) == nil {
			st.Indexes++
		}
	}
	old := func(e fs.DirEntry) bool {
		info, err := e.Info()
		return err == nil && info.ModTime().Before(cutoff)
	}
	objs, _ := os.ReadDir(filepath.Join(root, "objects"))
	for _, e := range objs {
		if !referenced[e.Name()] && old(e) && os.Remove(filepath.Join(root, "objects", e.Name())) == nil {
			st.Objects++
		}
	}
	ders, _ := os.ReadDir(filepath.Join(root, "derived"))
	for _, e := range ders {
		hash, _, _ := strings.Cut(e.Name(), ".")
		if !referenced[hash] && old(e) && os.Remove(filepath.Join(root, "derived", e.Name())) == nil {
			st.Derived++
		}
	}
	return st, ctx.Err()
}
