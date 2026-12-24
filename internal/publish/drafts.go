package publish

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// Target is where a file operation reads and writes: the live site, or one of its drafts.
type Target struct {
	Site  string
	Draft string // "" = live
}

// Live is the target of a site's live files.
func Live(site string) Target { return Target{Site: site} }

// DraftTTL is how long an untouched draft is kept (ADR-0028).
const DraftTTL = 14 * 24 * time.Hour

// Draft states.
const (
	DraftOpen      = "open"
	DraftPublished = "published"
	DraftExpired   = "expired"
)

// Draft is an unpublished set of a site's files (ADR-0028). It starts as a copy of the live
// generation, shares its content-addressed objects, and is changed through the same write path
// as the live site. No domain serves it.
type Draft struct {
	ID             string    `json:"id"`
	SiteID         string    `json:"site_id"`
	SessionID      string    `json:"session_id,omitempty"`
	BaseGeneration int64     `json:"base_generation"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
	ExpiresAt      time.Time `json:"expires_at"`
	// PublishedGeneration is the release the draft became, once published.
	PublishedGeneration int64 `json:"published_generation,omitempty"`
}

// DraftChange is one file a draft adds, changes or removes against the release it started from.
type DraftChange struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"` // created | changed | deleted
	Size   int64  `json:"size"` // the draft's size; the old size for a deleted file
	Before int64  `json:"before,omitempty"`
}

// Draft refusals.
var (
	ErrDraftNotFound = refuse("draft.not_found", nil)
	// ErrLiveChanged: live moved on since the draft started; publishing would overwrite it.
	ErrLiveChanged = refuse("draft.live_changed", nil)
)

func newDraftID() string {
	b := make([]byte, 10)
	rand.Read(b)
	return "d_" + hex.EncodeToString(b)
}

// CreateDraft starts a draft of a site from its live generation. sessionID ties it to an agent
// session (one open draft per session); it may be empty.
func (p *Publisher) CreateDraft(ctx context.Context, site, sessionID string) (Draft, error) {
	unlock := p.lock(site)
	defer unlock()
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return Draft{}, err
	}
	if ix == nil {
		return Draft{}, ErrNotFound
	}
	id := newDraftID()
	now := p.now()
	dix := &content.Index{Version: content.IndexVersion, Site: site, Generation: gen, CreatedAt: now.UTC(),
		Files: ix.Files, Redirects: ix.Redirects, Dirs: ix.Dirs}
	if err := p.store.WriteDraft(dix, id); err != nil {
		return Draft{}, err
	}
	if _, err := p.db.W.ExecContext(ctx, `INSERT INTO drafts (id, site_id, session_id, base_generation, state, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'open', ?, ?)`, id, site, sessionID, gen, now.UnixMilli(), now.UnixMilli()); err != nil {
		p.store.RemoveDraft(site, id)
		if isUniqueErr(err) {
			return Draft{}, refuse("draft.exists", nil)
		}
		return Draft{}, err
	}
	return p.GetDraft(ctx, id)
}

func isUniqueErr(err error) bool { return err != nil && strings.Contains(err.Error(), "UNIQUE") }

// GetDraft returns a draft by id, whatever its state.
func (p *Publisher) GetDraft(ctx context.Context, id string) (Draft, error) {
	if !content.ValidDraftID(id) {
		return Draft{}, ErrDraftNotFound
	}
	var d Draft
	var created, updated int64
	err := p.db.R.QueryRowContext(ctx, `SELECT d.id, d.site_id, d.session_id, d.base_generation, d.state, d.created_at, d.updated_at,
		d.published_generation FROM drafts d JOIN sites s ON s.id = d.site_id AND s.deleted_at IS NULL WHERE d.id = ?`, id).
		Scan(&d.ID, &d.SiteID, &d.SessionID, &d.BaseGeneration, &d.State, &created, &updated, &d.PublishedGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return Draft{}, ErrDraftNotFound
	}
	if err != nil {
		return Draft{}, err
	}
	d.CreatedAt, d.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	d.ExpiresAt = d.UpdatedAt.Add(DraftTTL)
	if d.State == DraftOpen && !p.now().Before(d.ExpiresAt) {
		d.State = DraftExpired // ExpireDrafts removes its files on its next run
	}
	return d, nil
}

// openDraft returns the open draft t names; it must belong to t.Site.
func (p *Publisher) openDraft(ctx context.Context, t Target) (Draft, error) {
	d, err := p.GetDraft(ctx, t.Draft)
	if err != nil {
		return Draft{}, err
	}
	if d.SiteID != t.Site {
		return Draft{}, ErrDraftNotFound
	}
	if d.State != DraftOpen {
		return Draft{}, refuse("draft.closed", map[string]any{"state": d.State})
	}
	return d, nil
}

// targetIndex returns the files of a target and its generation: the live generation, or for a
// draft the base generation it started from.
func (p *Publisher) targetIndex(ctx context.Context, t Target) (*content.Index, int64, error) {
	if t.Draft == "" {
		return p.CurrentIndex(ctx, t.Site)
	}
	d, err := p.openDraft(ctx, t)
	if err != nil {
		return nil, 0, err
	}
	ix, err := p.store.ReadDraft(t.Site, t.Draft, d.BaseGeneration)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, ErrDraftNotFound // e.g. a database restored without the draft's files
	}
	if err != nil {
		return nil, 0, err
	}
	return ix, d.BaseGeneration, nil
}

// saveDraft stores a draft's new files. The caller holds the site lock.
func (p *Publisher) saveDraft(ctx context.Context, t Target, before *content.Index, files map[string]*content.Entry, dirs []string) error {
	now := p.now()
	ix := &content.Index{Version: content.IndexVersion, Site: t.Site, Generation: before.Generation, CreatedAt: now.UTC(),
		Files: files, Redirects: before.Redirects, Dirs: pruneDirs(dirs, files)}
	if err := p.store.WriteDraft(ix, t.Draft); err != nil {
		return err
	}
	_, err := p.db.W.ExecContext(ctx, `UPDATE drafts SET updated_at = ? WHERE id = ? AND state = 'open'`, now.UnixMilli(), t.Draft)
	return err
}

// DraftChanges lists what a draft adds, changes and removes against the release it started
// from, in path order.
func (p *Publisher) DraftChanges(ctx context.Context, site, draft string) ([]DraftChange, error) {
	t := Target{Site: site, Draft: draft}
	ix, base, err := p.targetIndex(ctx, t)
	if err != nil {
		return nil, err
	}
	old, err := p.generationIndex(site, base)
	if err != nil {
		return nil, err
	}
	out := []DraftChange{}
	for _, path := range slices.Sorted(maps.Keys(ix.Files)) {
		e, was := ix.Files[path], old.Files[path]
		switch {
		case was == nil:
			out = append(out, DraftChange{Path: path, Kind: "created", Size: e.Size})
		case was.SHA256 != e.SHA256:
			out = append(out, DraftChange{Path: path, Kind: "changed", Size: e.Size, Before: was.Size})
		}
	}
	for path, was := range old.Files {
		if ix.Files[path] == nil {
			out = append(out, DraftChange{Path: path, Kind: "deleted", Size: was.Size})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func (p *Publisher) generationIndex(site string, gen int64) (*content.Index, error) {
	b, err := os.ReadFile(filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(site, gen))))
	if err != nil {
		return nil, err
	}
	return content.ParseIndex(b, site, gen)
}

// PublishDraft makes a draft the site's new live release through the normal atomic publish,
// with the draft's base generation as the expected live one: when live moved on meanwhile it
// refuses with ErrLiveChanged and nothing is overwritten. Rollback works as for any release.
func (p *Publisher) PublishDraft(ctx context.Context, site, draft, source string) (int64, error) {
	unlock := p.lock(site)
	defer unlock()
	t := Target{Site: site, Draft: draft}
	ix, base, err := p.targetIndex(ctx, t)
	if err != nil {
		return 0, err
	}
	var cur int64
	if err := p.db.R.QueryRowContext(ctx, `SELECT current_generation FROM sites WHERE id = ? AND deleted_at IS NULL`, site).Scan(&cur); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if cur != base {
		return 0, ErrLiveChanged
	}
	gen, err := p.commit(ctx, site, base, change{files: ix.Files, dirs: ix.Dirs, reason: "draft", source: source})
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) && pe.Code == "site.conflict" {
			return 0, ErrLiveChanged
		}
		return 0, err
	}
	if _, err := p.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE drafts SET state = 'published', published_generation = ?, updated_at = ?
		WHERE id = ?`, gen, p.now().UnixMilli(), draft); err != nil {
		return gen, err
	}
	p.store.RemoveDraft(site, draft)
	return gen, nil
}

// DiscardDraft deletes a draft and its index; files only it used go with the next collection.
func (p *Publisher) DiscardDraft(ctx context.Context, site, draft string) error {
	d, err := p.GetDraft(ctx, draft)
	if err != nil {
		return err
	}
	if d.SiteID != site {
		return ErrDraftNotFound
	}
	unlock := p.lock(site)
	defer unlock()
	if _, err := p.db.W.ExecContext(ctx, `DELETE FROM drafts WHERE id = ?`, draft); err != nil {
		return err
	}
	return p.store.RemoveDraft(site, draft)
}

// ExpireDrafts marks drafts untouched for DraftTTL as expired and removes their files, and
// forgets the drafts of deleted sites and those published long ago. It runs with the periodic
// garbage collection.
func (p *Publisher) ExpireDrafts(ctx context.Context) (int, error) {
	cutoff := p.now().Add(-DraftTTL).UnixMilli()
	rows, err := p.db.R.QueryContext(ctx, `SELECT d.id, d.site_id FROM drafts d LEFT JOIN sites s ON s.id = d.site_id
		WHERE (d.state = 'open' AND d.updated_at <= ?) OR s.id IS NULL OR s.deleted_at IS NOT NULL`, cutoff)
	if err != nil {
		return 0, err
	}
	type item struct{ id, site string }
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.site); err != nil {
			rows.Close()
			return 0, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, it := range items {
		unlock := p.lock(it.site)
		res, err := p.db.W.ExecContext(ctx, `UPDATE drafts SET state = 'expired' WHERE id = ? AND state = 'open'`, it.id)
		if err == nil {
			if c, _ := res.RowsAffected(); c > 0 {
				n++
			}
			err = p.store.RemoveDraft(it.site, it.id)
		}
		unlock()
		if err != nil {
			return n, err
		}
	}
	// Closed drafts are only a note for the panel; after a while they are forgotten.
	_, err = p.db.W.ExecContext(ctx, `DELETE FROM drafts WHERE state <> 'open' AND updated_at <= ?`, p.now().Add(-2*DraftTTL).UnixMilli())
	return n, err
}

// openDrafts lists, per open draft of a site, its id and base generation, for the
// garbage collection: a draft keeps its objects and the release it is compared with.
func (p *Publisher) openDrafts(ctx context.Context, site string) (map[string]int64, error) {
	rows, err := p.db.R.QueryContext(ctx, `SELECT id, base_generation FROM drafts WHERE site_id = ? AND state = 'open'`, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var base int64
		if err := rows.Scan(&id, &base); err != nil {
			return nil, err
		}
		out[id] = base
	}
	return out, rows.Err()
}

// DraftUpdate is what UpdateDraftFromLive did.
type DraftUpdate struct {
	Base int64 `json:"base_generation"` // the live release the draft now starts from
	// Conflicts are files the draft and live both changed since the draft started, differently.
	// The draft takes the live version of them; its own change there must be made again.
	Conflicts []string `json:"conflicts"`
}

// UpdateDraftFromLive moves a draft onto the current live release (QA: a publish refused for a
// changed live site was a dead end). Every file the draft changed since its old base is carried
// over; a file live changed meanwhile as well, to something else, keeps the live version and is
// listed as a conflict. Nothing live is overwritten.
func (p *Publisher) UpdateDraftFromLive(ctx context.Context, site, draft string) (DraftUpdate, error) {
	unlock := p.lock(site)
	defer unlock()
	t := Target{Site: site, Draft: draft}
	dix, base, err := p.targetIndex(ctx, t)
	if err != nil {
		return DraftUpdate{}, err
	}
	live, cur, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return DraftUpdate{}, err
	}
	if live == nil {
		return DraftUpdate{}, ErrNotFound
	}
	out := DraftUpdate{Base: cur, Conflicts: []string{}}
	if cur == base {
		return out, nil
	}
	old, err := p.generationIndex(site, base)
	if err != nil {
		return DraftUpdate{}, err
	}
	same := func(a, b *content.Entry) bool {
		return a == nil && b == nil || a != nil && b != nil && a.SHA256 == b.SHA256
	}
	files := maps.Clone(live.Files)
	paths := map[string]bool{}
	for p := range dix.Files {
		paths[p] = true
	}
	for p := range old.Files {
		paths[p] = true
	}
	for path := range paths {
		mine, was := dix.Files[path], old.Files[path]
		if same(mine, was) {
			continue // the draft did not touch it: live's version stays
		}
		theirs := live.Files[path]
		switch {
		case same(theirs, was) || same(theirs, mine):
			if mine == nil {
				delete(files, path)
			} else {
				files[path] = mine
			}
		default:
			out.Conflicts = append(out.Conflicts, path)
		}
	}
	slices.Sort(out.Conflicts)
	dirs := slices.Clone(live.Dirs)
	for _, d := range dix.Dirs {
		if !slices.Contains(old.Dirs, d) && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	now := p.now()
	nix := &content.Index{Version: content.IndexVersion, Site: site, Generation: cur, CreatedAt: now.UTC(),
		Files: files, Redirects: live.Redirects, Dirs: pruneDirs(dirs, files)}
	if err := p.store.WriteDraft(nix, draft); err != nil {
		return DraftUpdate{}, err
	}
	if _, err := p.db.W.ExecContext(ctx, `UPDATE drafts SET base_generation = ?, updated_at = ? WHERE id = ? AND state = 'open'`,
		cur, now.UnixMilli(), draft); err != nil {
		// The index must match the recorded base, or the draft could not be read any more.
		_ = p.store.WriteDraft(dix, draft)
		return DraftUpdate{}, err
	}
	return out, nil
}
