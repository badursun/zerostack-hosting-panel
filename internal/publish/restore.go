package publish

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
)

// Pinned is a site's state at one moment, for a backup.
type Pinned struct {
	Site  Site
	Index *content.Index
}

// Pin reads a site and the index of its current generation under the site's write lock, so
// both belong together. onPin runs before the lock is released (to protect the generation
// from garbage collection).
func (p *Publisher) Pin(ctx context.Context, id string, onPin func(generation int64)) (Pinned, error) {
	unlock := p.lock(id)
	defer unlock()
	s, err := p.Get(ctx, id)
	if err != nil {
		return Pinned{}, err
	}
	ix, gen, err := p.CurrentIndex(ctx, id)
	if err != nil {
		return Pinned{}, err
	}
	if ix == nil {
		return Pinned{}, ErrNotFound
	}
	onPin(gen)
	return Pinned{Site: s, Index: ix}, nil
}

// SiteMeta is what a restore can bring back besides the files.
type SiteMeta struct {
	Name             string             `json:"name"`
	State            string             `json:"state"`
	OpensOn          string             `json:"opens_on"`
	ExpiresOn        string             `json:"expires_on"`
	Domains          []DomainInput      `json:"domains"`
	Redirects        []content.Redirect `json:"redirects"`
	MinifyEnabled    bool               `json:"minify_enabled,omitempty"`
	MinifyKeep       []string           `json:"minify_keep,omitempty"`
	OwnerEmail       string             `json:"owner_email,omitempty"`
	OwnerNotice      bool               `json:"owner_notice,omitempty"`
	FormsEnabled     bool               `json:"forms_enabled,omitempty"`
	FormsSettings    json.RawMessage    `json:"forms_settings,omitempty"`
	Maintenance      bool               `json:"maintenance,omitempty"`
	MaintenanceUntil string             `json:"maintenance_until,omitempty"`
	HoldingPage      json.RawMessage    `json:"holding_page,omitempty"`
}

// RestoreInput describes one site's backup.
type RestoreInput struct {
	ID          string
	ZipPath     string
	Fingerprint string // of the archived files; anything else is refused
	Bytes       int64  // total size of the files
	Dirs        []string
	// Meta also restores name, dates, state, domains and redirects. Required for a site
	// that was deleted.
	Meta   *SiteMeta
	Source string
	// AllowExternal is the installation's policy for redirects to other hosts.
	AllowExternal bool
}

// Restore publishes the files of a backup as a new release. The live site is untouched until
// everything was read and matches the backup's fingerprint.
func (p *Publisher) Restore(ctx context.Context, in RestoreInput) (Report, error) {
	if !content.ValidSiteID(in.ID) {
		return Report{}, ErrNotFound
	}
	unlock := p.lock(in.ID)
	defer unlock()
	var gen int64
	var deleted *int64
	err := p.db.W.QueryRowContext(ctx, `SELECT current_generation, deleted_at FROM sites WHERE id = ?`, in.ID).Scan(&gen, &deleted)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return Report{}, err
	}
	if (missing || deleted != nil) && in.Meta == nil {
		return Report{}, refuse("restore.metadata_required", nil)
	}
	if in.Meta != nil {
		meta := *in.Meta // checked and normalized without touching the caller's copy
		meta.Domains, meta.Redirects = slices.Clone(meta.Domains), slices.Clone(meta.Redirects)
		in.Meta = &meta
		if err := p.checkMeta(ctx, in.ID, in.Meta, in.AllowExternal); err != nil {
			return Report{}, err
		}
	}
	wantMinify, keep, err := p.MinifySetting(ctx, in.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Report{}, err
	}
	if in.Meta != nil {
		wantMinify, keep = in.Meta.MinifyEnabled, in.Meta.MinifyKeep
	}
	files, rep, err := p.ingestBackup(ctx, in)
	if err != nil {
		return rep, err
	}
	if wantMinify {
		if err := p.minifyChangedEntries(ctx, in.ID, files, allChanged(files), keep); err != nil {
			return rep, err
		}
	}
	c := change{files: files, dirs: in.Dirs, reason: "restore", source: in.Source}
	if m := in.Meta; m != nil {
		redirects := slices.Clone(m.Redirects)
		if redirects == nil {
			redirects = []content.Redirect{}
		}
		c.redirects = &redirects
		c.tx = func(t *sql.Tx) error { return p.restoreMeta(ctx, t, in.ID, m, redirects) }
	}
	_, err = p.commit(ctx, in.ID, gen, c)
	return rep, err
}

func (p *Publisher) checkMeta(ctx context.Context, id string, m *SiteMeta, allowExternal bool) error {
	if _, err := validName(m.Name); err != nil {
		return err
	}
	if m.State != manifest.StateActive && m.State != manifest.StateSuspended {
		return refuse("site.invalid_state", nil)
	}
	if m.Maintenance {
		if m.State != manifest.StateActive {
			return refuse("site.invalid_state", nil)
		}
		if strings.TrimSpace(m.MaintenanceUntil) != "" {
			t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.MaintenanceUntil))
			if err != nil {
				return refuse("site.invalid_maintenance_until", nil)
			}
			m.MaintenanceUntil = t.UTC().Format(time.RFC3339)
		}
	} else {
		m.MaintenanceUntil = ""
	}
	if raw := strings.TrimSpace(string(m.HoldingPage)); raw != "" && raw != "null" {
		var pg holding.Page
		if err := json.Unmarshal(m.HoldingPage, &pg); err != nil {
			return refuse("holding.invalid_page", nil)
		}
		pg, err := holding.NormalizePage(pg)
		if err != nil {
			var he *holding.Error
			if errors.As(err, &he) {
				return refuse(he.Code, nil)
			}
			return err
		}
		b, err := json.Marshal(pg)
		if err != nil {
			return err
		}
		m.HoldingPage = b
	} else {
		m.HoldingPage = nil
	}
	ownerEmail, err := normalizeOwnerEmail(m.OwnerEmail)
	if err != nil {
		return err
	}
	m.OwnerEmail = ownerEmail
	if m.OwnerNotice && ownerEmail == "" {
		return refuse("site.owner_email_required", nil)
	}
	if _, _, err := parseDates(m.OpensOn, m.ExpiresOn); err != nil {
		return err
	}
	primaries := 0
	for i, d := range m.Domains {
		n, err := p.normalizeDomain(d.Name)
		if err != nil {
			return err
		}
		if taken, err := p.domainTaken(ctx, n, id); err != nil {
			return err
		} else if taken {
			return refuse("domain.taken", map[string]any{"domain": n})
		}
		m.Domains[i].Name = n
		if d.Primary {
			primaries++
		}
	}
	if primaries != 1 {
		return refuse("domain.primary_required", nil)
	}
	return checkRedirects(m.Redirects, allowExternal)
}

func (p *Publisher) restoreMeta(ctx context.Context, t *sql.Tx, id string, m *SiteMeta, redirects []content.Redirect) error {
	now := p.now().UnixMilli()
	ownerNotice, formsEnabled := 0, 0
	if m.OwnerNotice {
		ownerNotice = 1
	}
	if m.FormsEnabled {
		formsEnabled = 1
	}
	formsSettings := strings.TrimSpace(string(m.FormsSettings))
	if formsSettings == "" {
		formsSettings = "{}"
	}
	maintenance, untilMs := 0, int64(0)
	if m.Maintenance {
		maintenance = 1
		if strings.TrimSpace(m.MaintenanceUntil) != "" {
			if t, err := time.Parse(time.RFC3339, strings.TrimSpace(m.MaintenanceUntil)); err == nil {
				untilMs = t.UTC().UnixMilli()
			}
		}
	}
	holdingPage := ""
	if raw := strings.TrimSpace(string(m.HoldingPage)); raw != "" && raw != "null" {
		holdingPage = raw
	}
	if _, err := t.ExecContext(ctx, `INSERT INTO sites (id, name, state, opens_on, expires_on, created_at, updated_at, minify_enabled, minify_keep, owner_email, owner_notice, forms_enabled, forms_settings, maintenance, maintenance_until, holding_page) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, state = excluded.state, opens_on = excluded.opens_on,
		expires_on = excluded.expires_on, updated_at = excluded.updated_at, minify_enabled = excluded.minify_enabled, minify_keep = excluded.minify_keep,
		owner_email = excluded.owner_email, owner_notice = excluded.owner_notice, forms_enabled = excluded.forms_enabled, forms_settings = excluded.forms_settings,
		maintenance = excluded.maintenance, maintenance_until = excluded.maintenance_until, holding_page = excluded.holding_page, deleted_at = NULL`,
		id, m.Name, m.State, m.OpensOn, m.ExpiresOn, now, now, m.MinifyEnabled, keepJSON(m.MinifyKeep), m.OwnerEmail, ownerNotice, formsEnabled, formsSettings, maintenance, untilMs, holdingPage); err != nil {
		return err
	}
	if _, err := t.ExecContext(ctx, `DELETE FROM site_domains WHERE site_id = ?`, id); err != nil {
		return err
	}
	for _, d := range m.Domains {
		res, err := t.ExecContext(ctx, `INSERT INTO site_domains (domain, site_id, is_primary, redirect) VALUES (?, ?, ?, ?)
			ON CONFLICT(domain) DO NOTHING`, d.Name, id, d.Primary, d.Redirect && !d.Primary)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return refuse("domain.taken", map[string]any{"domain": d.Name})
		}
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
}

// ingestBackup stores the files of a backup archive. Unlike an upload nothing is skipped or
// re-rooted: the set of paths and contents must be exactly what was backed up.
func (p *Publisher) ingestBackup(ctx context.Context, in RestoreInput) (map[string]*content.Entry, Report, error) {
	bad := func(detail string) error { return refuse("restore.archive_damaged", map[string]any{"detail": detail}) }
	z, err := zip.OpenReader(in.ZipPath)
	if err != nil {
		return nil, Report{}, bad("zip")
	}
	defer z.Close()
	files := map[string]*content.Entry{}
	rep := Report{Skipped: map[string][]string{}}
	left := in.Bytes
	for _, f := range z.File {
		if err := ctx.Err(); err != nil {
			return nil, rep, err
		}
		path := "/" + f.Name
		if !content.ValidURLPath(path) || files[path] != nil || !f.Mode().IsRegular() {
			return nil, rep, bad("path")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, rep, bad("entry")
		}
		hash, size, err := p.store.PutObject(in.ID, io.LimitReader(rc, left+1))
		rc.Close()
		if err != nil {
			if errors.Is(err, zip.ErrChecksum) || errors.Is(err, zip.ErrFormat) {
				return nil, rep, bad("entry")
			}
			return nil, rep, fmt.Errorf("store %s: %w", path, err)
		}
		if left -= size; left < 0 {
			return nil, rep, bad("size")
		}
		files[path] = &content.Entry{SHA256: hash, Size: size, MTime: f.Modified.UTC().Truncate(time.Second),
			Type: p.typeOfObject(in.ID, path, hash), Cache: policy.CacheClass(path)}
		rep.Files++
		rep.Bytes += size
	}
	if Fingerprint(files) != in.Fingerprint {
		return nil, rep, bad("fingerprint")
	}
	// Rules may have become stricter since the backup.
	for path := range files {
		if ok, reason := policy.Publishable(path); !ok {
			delete(files, path)
			rep.Skipped[reason] = append(rep.Skipped[reason], path)
			rep.SkippedTotal++
		}
	}
	return files, rep, p.derive(ctx, in.ID, files)
}

// DropMissing marks the sites not in keep as deleted: after a disaster recovery they exist in
// the restored database but have no content in the restore point. It returns their names.
func (p *Publisher) DropMissing(ctx context.Context, keep map[string]bool) ([]string, error) {
	list, err := p.List(ctx)
	if err != nil {
		return nil, err
	}
	var dropped []string
	for _, s := range list {
		if keep[s.ID] {
			continue
		}
		dropped = append(dropped, s.Name)
		if err := p.db.Tx(ctx, func(t *sql.Tx) error {
			if _, err := t.ExecContext(ctx, `UPDATE sites SET deleted_at = ? WHERE id = ?`, p.now().UnixMilli(), s.ID); err != nil {
				return err
			}
			_, err := t.ExecContext(ctx, `DELETE FROM site_domains WHERE site_id = ?`, s.ID)
			return err
		}); err != nil {
			return dropped, err
		}
	}
	return dropped, p.WriteManifest(ctx, "")
}
