package publish

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// RetainReleases is how many releases per site stay available for rollback (ADR-0009).
const RetainReleases = 10

// Release is one published generation of a site.
type Release struct {
	Generation  int64     `json:"generation"`
	Reason      string    `json:"reason"`
	Source      string    `json:"source"`
	Files       int       `json:"files"`
	Bytes       int64     `json:"bytes"`
	Fingerprint string    `json:"fingerprint"`
	CreatedAt   time.Time `json:"created_at"`
	Current     bool      `json:"current"`
	// Available: the release's index is still on disk (always true within RetainReleases).
	Available bool `json:"available"`
}

// Releases lists the newest committed releases of a site, newest first.
func (p *Publisher) Releases(ctx context.Context, id string) ([]Release, error) {
	cur, err := p.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	rows, err := p.db.W.QueryContext(ctx, `SELECT generation, reason, source, files, bytes, fingerprint, created_at
		FROM publications WHERE site_id = ? AND state = 'committed' ORDER BY generation DESC LIMIT ?`, id, RetainReleases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Release{}
	for rows.Next() {
		var r Release
		var at int64
		if err := rows.Scan(&r.Generation, &r.Reason, &r.Source, &r.Files, &r.Bytes, &r.Fingerprint, &at); err != nil {
			return nil, err
		}
		r.CreatedAt = time.UnixMilli(at).UTC()
		r.Current = r.Generation == cur.Generation
		_, statErr := os.Stat(filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(id, r.Generation))))
		r.Available = statErr == nil
		out = append(out, r)
	}
	return out, rows.Err()
}

// retainedGenerations are the generations GC must keep for rollback.
func (p *Publisher) retainedGenerations(ctx context.Context, id string) ([]int64, error) {
	rows, err := p.db.W.QueryContext(ctx, `SELECT generation FROM publications WHERE site_id = ? AND state = 'committed'
		ORDER BY generation DESC LIMIT ?`, id, RetainReleases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var g int64
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Rollback publishes the files, folders and redirects of an earlier release as a new release.
// History only moves forward: the rollback itself is a release and can be undone the same way.
func (p *Publisher) Rollback(ctx context.Context, id string, generation int64) (int64, error) {
	unlock := p.lock(id)
	defer unlock()
	_, cur, err := p.CurrentIndex(ctx, id)
	if err != nil {
		return 0, err
	}
	if generation == cur {
		return 0, refuse("release.current", nil)
	}
	retained, err := p.retainedGenerations(ctx, id)
	if err != nil {
		return 0, err
	}
	if !slices.Contains(retained, generation) {
		return 0, refuse("release.not_found", nil)
	}
	b, err := os.ReadFile(filepath.Join(p.contentDir, filepath.FromSlash(content.IndexPath(id, generation))))
	if errors.Is(err, os.ErrNotExist) {
		return 0, refuse("release.not_found", nil)
	}
	if err != nil {
		return 0, err
	}
	old, err := content.ParseIndex(b, id, generation)
	if err != nil {
		return 0, err
	}
	// Every object of the release must still exist (GC keeps them; check before publishing).
	exists := func(hash string) bool {
		_, err := os.Stat(p.store.ObjectFile(id, hash))
		return err == nil
	}
	minified := false // the setting goes back with the release, or the panel would show the wrong one
	for _, e := range old.Files {
		minified = minified || e.Serve != nil
		if !exists(e.SHA256) || (e.Serve != nil && !exists(e.Serve.SHA256)) {
			return 0, refuse("release.incomplete", nil)
		}
	}
	files := maps.Clone(old.Files)
	if _, err := p.refreshTypes(id, files); err != nil {
		return 0, err
	}
	redirects := slices.Clone(old.Redirects)
	if redirects == nil {
		redirects = []content.Redirect{}
	}
	return p.commit(ctx, id, cur, change{files: files, dirs: old.Dirs, redirects: &redirects, reason: "rollback",
		source: "#" + strconv.FormatInt(generation, 10), tx: func(t *sql.Tx) error {
			if _, err := t.ExecContext(ctx, `UPDATE sites SET minify_enabled = ? WHERE id = ?`, minified, id); err != nil {
				return err
			}
			if _, err := t.ExecContext(ctx, `DELETE FROM site_redirects WHERE site_id = ?`, id); err != nil {
				return err
			}
			for i, r := range redirects {
				if _, err := t.ExecContext(ctx, `INSERT INTO site_redirects (site_id, from_path, to_target, code, position) VALUES (?, ?, ?, ?, ?)`,
					id, r.From, r.To, r.Code, i); err != nil {
					return err
				}
			}
			return nil
		}})
}

// keepHistory is how many publication records of a site are kept, failed ones included.
const keepHistory = 100

// PruneHistory drops old publication records, so that a site published by a webhook all day does
// not grow the database forever. Records that a rollback needs always stay.
func (p *Publisher) PruneHistory(ctx context.Context) error {
	_, err := p.db.W.ExecContext(ctx, `DELETE FROM publications WHERE state != 'staging' AND id IN (
		SELECT id FROM (SELECT id,
			row_number() OVER (PARTITION BY site_id ORDER BY generation DESC) AS place,
			sum(state = 'committed') OVER (PARTITION BY site_id ORDER BY generation DESC) AS committed
			FROM publications) WHERE place > ? AND committed > ?)`, keepHistory, RetainReleases)
	return err
}
