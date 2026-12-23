// Package publish owns every change to published content. The database holds the desired
// state; each change to a site's files or redirects writes new content-addressed objects and
// an immutable index generation, commits the generation in the database, and then rewrites the
// publication manifest atomically. Origin only ever sees complete generations.
package publish

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/archive"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// Error is a refusal with a stable code for the UI.
type Error struct {
	Code   string
	Params map[string]any
}

func (e *Error) Error() string { return e.Code }

func refuse(code string, params map[string]any) error { return &Error{Code: code, Params: params} }

// ErrNotFound means the site does not exist.
var ErrNotFound = refuse("site.not_found", nil)

// Publisher applies changes to sites.
type Publisher struct {
	db         *db.DB
	store      content.Store
	contentDir string
	log        *slog.Logger
	loc        *time.Location
	panelHost  string
	Limits     archive.Limits
	// BrotliQuality is used when publishing (Optimize uses 11).
	BrotliQuality int
	// OnChange is called after the manifest changed (proxy reconcile hooks in here).
	OnChange func(siteID string)
	// PreviewHost enables previews on this host (ADR-0010); empty disables them.
	PreviewHost string
	// PanelOrigin is the panel's origin, allowed to frame site thumbnails.
	PanelOrigin string

	locks      sync.Map // site id → *sync.Mutex
	manifestMu sync.Mutex
	now        func() time.Time
}

// New creates a publisher writing to <dataDir>/content.
func New(d *db.DB, dataDir, panelHost string, loc *time.Location, log *slog.Logger) (*Publisher, error) {
	dir := filepath.Join(dataDir, "content")
	if err := os.MkdirAll(filepath.Join(dir, "sites"), 0o755); err != nil {
		return nil, err
	}
	return &Publisher{db: d, store: content.Store{Root: dir}, contentDir: dir, log: log, loc: loc,
		panelHost: panelHost, Limits: archive.DefaultLimits, BrotliQuality: 9, now: time.Now}, nil
}

// Store exposes the content store (read access for the API).
func (p *Publisher) Store() content.Store { return p.store }

// SetClock sets the publisher's time source; nil restores time.Now. Tests use it to pin the
// current day instead of depending on the wall clock.
func (p *Publisher) SetClock(now func() time.Time) {
	if now == nil {
		now = time.Now
	}
	p.now = now
}

func (p *Publisher) lock(site string) func() {
	m, _ := p.locks.LoadOrStore(site, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// LockSite holds a site's write lock (used by backups to pin a generation).
func (p *Publisher) LockSite(site string) func() { return p.lock(site) }

func newSiteID() string {
	b := make([]byte, 10)
	rand.Read(b)
	return "s_" + strings.ToLower(hex.EncodeToString(b))
}

// Fingerprint is the deterministic content fingerprint of a generation: sorted paths and
// content hashes. Metadata such as mtimes and derivatives does not affect it.
func Fingerprint(files map[string]*content.Entry) string {
	paths := slices.Sorted(maps.Keys(files))
	h := sha256.New()
	for _, p := range paths {
		h.Write([]byte(p))
		h.Write([]byte{0})
		h.Write([]byte(files[p].SHA256))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Progress reports how many publishable files of an archive have been processed so far.
// It may be called from several ingest workers; calls are serialized and done never decreases.
type Progress func(done, total int)

// Report summarizes an archive publication.
type Report struct {
	Files        int                 `json:"files"`
	Bytes        int64               `json:"bytes"`
	Skipped      map[string][]string `json:"skipped"`
	SkippedTotal int                 `json:"skipped_total"`
	Root         string              `json:"root,omitempty"`
}

const maxReportedSkips = 50

// ingestWorkers bounds the parallel writes (each does its own file fsync) so a publication
// with thousands of small files uses the disk queue without overwhelming it.
func ingestWorkers() int {
	n := runtime.GOMAXPROCS(0)
	if n < 4 {
		n = 4
	}
	if n > 8 {
		n = 8
	}
	return n
}

// ingest streams a validated archive into the store and returns the files of a generation.
// Workers write and fsync their files in parallel; the objects directory is fsynced once
// after every file finished, before any index or manifest can refer to them.
func (p *Publisher) ingest(ctx context.Context, site, zipPath string, onProgress Progress) (map[string]*content.Entry, Report, error) {
	plan, err := archive.Inspect(zipPath, p.Limits)
	if err != nil {
		return nil, Report{}, err
	}
	defer plan.Close()
	rep := Report{Skipped: map[string][]string{}, SkippedTotal: plan.SkippedCount(), Root: plan.Root}
	for reason, list := range plan.Skipped {
		rep.Skipped[reason] = list[:min(len(list), maxReportedSkips)]
	}
	files := make(map[string]*content.Entry, len(plan.Files))
	mtime := p.now().UTC().Truncate(time.Second)
	total := len(plan.Files)
	if onProgress != nil {
		onProgress(0, total)
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan archive.File)
	var mu sync.Mutex
	var firstErr error
	doneCount := 0
	setErr := func(err error) {
		mu.Lock()
		if firstErr == nil {
			firstErr = err
			cancel()
		}
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for range ingestWorkers() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for f := range jobs {
				if workCtx.Err() != nil {
					continue
				}
				rc, err := plan.Open(f)
				if err != nil {
					setErr(err)
					continue
				}
				hash, size, err := p.store.PutObjectStage(site, rc)
				closeErr := rc.Close()
				if err == nil {
					err = closeErr
				}
				if err != nil {
					var ae *archive.Error
					if errors.As(err, &ae) {
						setErr(err)
					} else {
						setErr(fmt.Errorf("store %s: %w", f.URLPath, err))
					}
					continue
				}
				e := &content.Entry{SHA256: hash, Size: size, MTime: mtime,
					Type: p.typeOfObject(site, f.URLPath, hash), Cache: policy.CacheClass(f.URLPath)}
				mu.Lock()
				files[f.URLPath] = e
				rep.Files++
				rep.Bytes += size
				doneCount++
				if onProgress != nil {
					onProgress(doneCount, total)
				}
				mu.Unlock()
			}
		}()
	}
feed:
	for _, f := range plan.Files {
		select {
		case jobs <- f:
		case <-workCtx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return nil, rep, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, rep, err
	}
	if err := p.store.SyncObjects(site); err != nil {
		return nil, rep, fmt.Errorf("sync objects %s: %w", site, err)
	}
	return files, rep, p.derive(ctx, site, files)
}

// derive precompresses entries in parallel. Failures leave the entry identity-only.
func (p *Publisher) derive(ctx context.Context, site string, files map[string]*content.Entry) error {
	type job struct{ e *content.Entry }
	jobs := make(chan job)
	var wg sync.WaitGroup
	workers := max(1, runtime.GOMAXPROCS(0)/2)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				enc, err := p.store.DeriveStaged(site, j.e.SHA256, j.e.Type, j.e.Size, p.BrotliQuality)
				if err != nil {
					p.log.Warn("precompression failed; serving identity", "site", site, "sha256", j.e.SHA256, "error", err)
					continue
				}
				j.e.Enc = enc
			}
		}()
	}
	for _, e := range files {
		if ctx.Err() != nil {
			break
		}
		if e.Enc == nil {
			jobs <- job{e}
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := p.store.SyncDerived(site); err != nil {
		p.log.Warn("derived files could not be synced; serving identity on restart", "site", site, "error", err)
	}
	return nil
}

// change is one publication: the files of the new generation and, optionally, new redirect
// rules and database changes that must commit atomically with it.
type actorKey struct{}

// WithActor marks releases made under ctx as made by actor (for example "mcp:Laptop"); the
// release list shows it before the release's own source.
func WithActor(ctx context.Context, actor string) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

func actorFrom(ctx context.Context) string {
	a, _ := ctx.Value(actorKey{}).(string)
	return a
}

type change struct {
	files     map[string]*content.Entry
	dirs      []string
	redirects *[]content.Redirect // nil: keep the stored rules
	reason    string
	source    string // what the release came from: a file name, a path, "#12" for a rollback
	tx        func(*sql.Tx) error
}

// commit writes a new generation for site (whose lock the caller holds) and publishes it.
func (p *Publisher) commit(ctx context.Context, site string, prevGen int64, c change) (int64, error) {
	files, dirs, reason, tx := c.files, c.dirs, c.reason, c.tx
	var redirects []content.Redirect
	if c.redirects != nil {
		redirects = *c.redirects
	} else {
		var err error
		if redirects, err = p.redirects(ctx, site); err != nil {
			return 0, err
		}
	}
	gen := prevGen + 1
	ix := &content.Index{Version: content.IndexVersion, Site: site, Generation: gen, CreatedAt: p.now().UTC(),
		Files: files, Redirects: redirects, Dirs: pruneDirs(dirs, files)}
	now := p.now().UnixMilli()
	var bytes int64
	for _, e := range files {
		bytes += e.Size
	}
	source := c.source
	if actor := actorFrom(ctx); actor != "" {
		// A release made by an MCP client says so in the release list (ADR-0027).
		source = strings.TrimSuffix(actor+" · "+source, " · ")
	}
	if len(source) > 300 {
		source = source[:300]
	}
	if _, err := p.db.W.ExecContext(ctx, `INSERT INTO publications (site_id, generation, reason, state, created_at, files, bytes, fingerprint, source)
		VALUES (?, ?, ?, 'staging', ?, ?, ?, ?, ?) ON CONFLICT (site_id, generation) DO UPDATE SET state = 'staging', reason = excluded.reason,
		created_at = excluded.created_at, files = excluded.files, bytes = excluded.bytes, fingerprint = excluded.fingerprint, source = excluded.source`,
		site, gen, reason, now, len(files), bytes, Fingerprint(files), source); err != nil {
		return 0, err
	}
	if err := p.clearStaleIndex(ctx, site, prevGen, gen); err != nil {
		p.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE publications SET state = 'failed' WHERE site_id = ? AND generation = ?`, site, gen)
		return 0, err
	}
	if err := p.store.WriteIndex(ix); err != nil {
		p.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE publications SET state = 'failed' WHERE site_id = ? AND generation = ?`, site, gen)
		return 0, err
	}
	err := p.db.Tx(ctx, func(t *sql.Tx) error {
		if tx != nil {
			if err := tx(t); err != nil {
				return err
			}
		}
		res, err := t.ExecContext(ctx, `UPDATE sites SET current_generation = ?, source_fingerprint = ?, updated_at = ?
			WHERE id = ? AND current_generation = ? AND deleted_at IS NULL`, gen, Fingerprint(files), now, site, prevGen)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return refuse("site.conflict", nil)
		}
		_, err = t.ExecContext(ctx, `UPDATE publications SET state = 'committed' WHERE site_id = ? AND generation = ?`, site, gen)
		return err
	})
	if err != nil {
		p.db.W.ExecContext(context.WithoutCancel(ctx), `UPDATE publications SET state = 'failed' WHERE site_id = ? AND generation = ?`, site, gen)
		os.Remove(filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(site, gen))))
		return 0, err
	}
	return gen, p.WriteManifest(ctx, site)
}

// clearStaleIndex removes an index file for gen that an interrupted publication left behind (a
// crash between WriteIndex and the commit, or a failed cleanup); without this the site could
// never be published again because generations are written only once. The caller holds the
// site lock; the database must still be at prevGen, so the file can never be the live index.
func (p *Publisher) clearStaleIndex(ctx context.Context, site string, prevGen, gen int64) error {
	var cur int64
	err := p.db.W.QueryRowContext(ctx, `SELECT current_generation FROM sites WHERE id = ?`, site).Scan(&cur)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if prevGen != 0 {
			return refuse("site.conflict", nil)
		}
	case err != nil:
		return err
	case cur != prevGen:
		return refuse("site.conflict", nil)
	}
	stale := filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(site, gen)))
	if err := os.Remove(stale); err == nil {
		p.log.Warn("removed index left by an interrupted publication", "site", site, "generation", gen)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// pruneDirs keeps only folders that have no file below them.
func pruneDirs(dirs []string, files map[string]*content.Entry) []string {
	var out []string
	for _, d := range dirs {
		used := false
		for f := range files {
			if strings.HasPrefix(f, d+"/") {
				used = true
				break
			}
		}
		if !used && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func (p *Publisher) redirects(ctx context.Context, site string) ([]content.Redirect, error) {
	rows, err := p.db.R.QueryContext(ctx, `SELECT from_path, to_target, code FROM site_redirects WHERE site_id = ? ORDER BY position`, site)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []content.Redirect
	for rows.Next() {
		var r content.Redirect
		if err := rows.Scan(&r.From, &r.To, &r.Code); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CurrentIndex loads the published index of a site (nil for a site without content).
func (p *Publisher) CurrentIndex(ctx context.Context, site string) (*content.Index, int64, error) {
	var gen int64
	err := p.db.R.QueryRowContext(ctx, `SELECT current_generation FROM sites WHERE id = ? AND deleted_at IS NULL`, site).Scan(&gen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil || gen == 0 {
		return nil, gen, err
	}
	b, err := os.ReadFile(filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(site, gen))))
	if err != nil {
		return nil, gen, err
	}
	ix, err := content.ParseIndex(b, site, gen)
	return ix, gen, err
}

// WriteManifest rebuilds the manifest from the database and writes it atomically.
func (p *Publisher) WriteManifest(ctx context.Context, changedSite string) error {
	p.manifestMu.Lock()
	defer p.manifestMu.Unlock()
	// A logo that cannot be written is missing on its page; it must not stop the sites from being published.
	if err := p.materializeLogos(ctx); err != nil {
		p.log.Warn("holding page logos could not be written", "error", err)
	}
	defaultPage, contact, err := p.defaultHolding(ctx)
	if err != nil {
		return err
	}
	m := &manifest.Manifest{Version: manifest.Version, GeneratedAt: p.now().UTC(), PublicLang: "en",
		Holding: &manifest.Holding{Page: defaultPage, Contact: contact},
		Sites:   map[string]manifest.Site{}, Hosts: map[string]manifest.Host{}}
	var lang string
	if err := p.db.W.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&lang); err == nil && lang != "" {
		m.PublicLang = lang
	}
	token, err := p.ProbeToken(ctx)
	if err != nil {
		return err
	}
	m.ProbeToken = token
	if p.PreviewHost != "" {
		key, err := p.PreviewKey(ctx)
		if err != nil {
			return err
		}
		m.PreviewHost, m.PreviewKey, m.PanelOrigin = p.PreviewHost, hex.EncodeToString(key), p.PanelOrigin
	}
	rows, err := p.db.W.QueryContext(ctx, `SELECT id, state, maintenance, maintenance_until, current_generation, holding_page FROM sites WHERE deleted_at IS NULL AND current_generation > 0`)
	if err != nil {
		return err
	}
	nowMs := p.now().UnixMilli()
	for rows.Next() {
		var id, state, rawPage string
		var maintenance int
		var until, gen int64
		if err := rows.Scan(&id, &state, &maintenance, &until, &gen, &rawPage); err != nil {
			rows.Close()
			return err
		}
		ms := manifest.Site{State: state, Index: gen}
		if strings.TrimSpace(rawPage) != "" {
			var pg holding.Page
			if err := json.Unmarshal([]byte(rawPage), &pg); err == nil {
				if pg, err = holding.NormalizePage(pg); err == nil {
					ms.Holding = &pg
				} else {
					p.log.Warn("site holding page is invalid; using the default", "site", id, "error", err)
				}
			}
		}
		if maintenance != 0 && (until == 0 || nowMs < until) {
			// Written as suspended so an origin from before maintenance ignores the new field
			// and still answers 503; a new origin reads Maintenance and serves its page.
			ms.State = manifest.StateSuspended
			ms.Maintenance = &manifest.Maintenance{}
			if until > 0 {
				t := time.UnixMilli(until).UTC()
				ms.Maintenance.Until = &t
			}
		}
		m.Sites[id] = ms
	}
	rows.Close()
	// An interrupted iteration must not publish a manifest that silently lacks sites.
	if err := rows.Err(); err != nil {
		return err
	}
	drows, err := p.db.W.QueryContext(ctx, `SELECT d.domain, d.site_id, d.redirect, (SELECT p.domain FROM site_domains p WHERE p.site_id = d.site_id AND p.is_primary = 1)
		FROM site_domains d`)
	if err != nil {
		return err
	}
	for drows.Next() {
		var domain, site string
		var redirect bool
		var primary sql.NullString
		if err := drows.Scan(&domain, &site, &redirect, &primary); err != nil {
			drows.Close()
			return err
		}
		if _, ok := m.Sites[site]; !ok {
			continue
		}
		h := manifest.Host{Site: site}
		if redirect && primary.Valid && primary.String != domain {
			h.RedirectTo = primary.String
		}
		m.Hosts[domain] = h
	}
	drows.Close()
	if err := drows.Err(); err != nil {
		return err
	}
	path := filepath.Join(p.contentDir, manifest.FileName)
	if prev, err := manifest.Read(path); err == nil {
		m.Serial = prev.Serial + 1
	} else {
		m.Serial = p.now().UnixMilli()
	}
	if err := manifest.Write(path, m); err != nil {
		return err
	}
	if p.OnChange != nil {
		p.OnChange(changedSite)
	}
	return nil
}

// ProbeToken returns the installation's routing-probe token, creating it on first use.
func (p *Publisher) ProbeToken(ctx context.Context) (string, error) {
	return p.randomSetting(ctx, "probe_token", 24)
}

// PreviewKey returns the key that signs preview links (ADR-0010), creating it on first use.
// It is shared with origin through the manifest, never with browsers.
func (p *Publisher) PreviewKey(ctx context.Context) ([]byte, error) {
	v, err := p.randomSetting(ctx, "preview_key", 32)
	if err != nil {
		return nil, err
	}
	return hex.DecodeString(v)
}

// randomSetting returns a random hex value stored under name, creating it once.
func (p *Publisher) randomSetting(ctx context.Context, name string, size int) (string, error) {
	var v string
	// The common case is an existing value, read on the pool so a GET (preview key)
	// does not wait behind a backup on the single writer connection. The read after the
	// insert stays on the writer because it must see the row just written.
	err := p.db.R.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, name).Scan(&v)
	if err == nil && v != "" {
		return v, nil
	}
	b := make([]byte, size)
	rand.Read(b)
	if _, err := p.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO NOTHING`, name, hex.EncodeToString(b), p.now().UnixMilli()); err != nil {
		return "", err
	}
	err = p.db.W.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, name).Scan(&v)
	return v, err
}

// Recover runs at startup: interrupted publications are marked failed (their partial files
// are garbage-collected) and the manifest is rebuilt from the database.
func (p *Publisher) Recover(ctx context.Context) error {
	res, err := p.db.W.ExecContext(ctx, `UPDATE publications SET state = 'failed' WHERE state = 'staging'`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		p.log.Warn("interrupted publications discarded", "count", n)
	}
	return p.WriteManifest(ctx, "")
}

// today is the current day in the business time zone.
func (p *Publisher) today() sites.Date { return sites.Today(p.now(), p.loc) }
