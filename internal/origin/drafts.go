package origin

import (
	"sync"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// maxDraftSites bounds the drafts kept ready for preview; a draft is read again when it is not
// among them, or when its index file changed.
const maxDraftSites = 8

// draftSites serves the preview of a site agent's draft (ADR-0028): the site as it is, with the
// draft's index in place of the live one. Drafts are never in the manifest; the index is read
// from the content directory on demand.
type draftSites struct {
	mu    sync.Mutex
	items map[string]draftSite
}

type draftSite struct {
	base        *site // the live site it was built over
	size, mtime int64
	site        *site
}

// get returns the draft as a site, or nil when the draft or its site is gone.
func (d *draftSites) get(files *content.Reader, snap *snapshot, siteID, draftID string) *site {
	base := snap.siteByID[siteID]
	if base == nil || files == nil {
		return nil
	}
	size, mtime, err := files.DraftStamp(siteID, draftID)
	if err != nil {
		d.forget(draftID)
		return nil
	}
	d.mu.Lock()
	it, ok := d.items[draftID]
	d.mu.Unlock()
	if ok && it.base == base && it.size == size && it.mtime == mtime {
		return it.site
	}
	ix, size, mtime, err := files.LoadDraft(siteID, draftID)
	if err != nil {
		return nil
	}
	s := *base
	s.index, s.redirects, s.queryPaths = ix, redirectMap(ix), queryPaths(ix)
	s.folded = sync.OnceValue(func() *content.Folded { return content.Fold(ix) })
	s.traffic = nil // a preview is not a visit
	d.mu.Lock()
	if d.items == nil {
		d.items = map[string]draftSite{}
	}
	if len(d.items) >= maxDraftSites {
		for k := range d.items {
			delete(d.items, k)
			break
		}
	}
	d.items[draftID] = draftSite{base: base, size: size, mtime: mtime, site: &s}
	d.mu.Unlock()
	return &s
}

func (d *draftSites) forget(draftID string) {
	d.mu.Lock()
	delete(d.items, draftID)
	d.mu.Unlock()
}
