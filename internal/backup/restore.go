package backup

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// download fetches an archive and refuses anything but the exact bytes that were backed up.
func (m *Manager) download(ctx context.Context, a Archive, path string) error {
	sum, size, err := m.Store.GetFile(ctx, a.Key, path, a.Size)
	if errors.Is(err, ErrNoObject) {
		return &publish.Error{Code: "restore.archive_missing"}
	}
	if err != nil {
		return err
	}
	if sum != a.SHA256 || size != a.Size {
		return &publish.Error{Code: "restore.archive_damaged", Params: map[string]any{"detail": "checksum"}}
	}
	return nil
}

// SiteResult is the outcome of restoring one site.
type SiteResult struct {
	Site string `json:"site"`
	Name string `json:"name"`
	publish.Report
	Err error `json:"-"`
}

// Restore publishes sites from a restore point, one after the other; a failure does not stop
// the others. metadata also restores names, dates, state, domains and redirects.
func (m *Manager) Restore(ctx context.Context, id string, sites []string, metadata bool) ([]SiteResult, error) {
	if !m.busy.TryLock() {
		return nil, ErrBusy
	}
	defer m.busy.Unlock()
	snap, err := m.Snapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	var out []SiteResult
	for _, site := range sites {
		i := slices.IndexFunc(snap.Sites, func(s SiteBackup) bool { return s.ID == site })
		if i < 0 {
			out = append(out, SiteResult{Site: site, Err: &publish.Error{Code: "restore.site_missing"}})
			continue
		}
		sb := snap.Sites[i]
		rep, err := m.restoreSite(ctx, m.Pub, id, sb, metadata)
		out = append(out, SiteResult{Site: site, Name: sb.Name, Report: rep, Err: err})
	}
	return out, nil
}

func (m *Manager) restoreSite(ctx context.Context, pub *publish.Publisher, snapshot string, sb SiteBackup, metadata bool) (publish.Report, error) {
	tmp, err := os.MkdirTemp(m.Dir, "restore-*")
	if err != nil {
		return publish.Report{}, err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "site.zip")
	if err := m.download(ctx, sb.Archive, path); err != nil {
		return publish.Report{}, err
	}
	in := publish.RestoreInput{ID: sb.ID, ZipPath: path, Fingerprint: sb.Fingerprint, Bytes: sb.Bytes, Dirs: sb.Dirs, Source: snapshot, AllowExternal: m.AllowExternal}
	if metadata {
		in.Meta = &sb.SiteMeta
	}
	return pub.Restore(ctx, in)
}

// ErrIncomplete means a recovery did not restore every site and was not finished.
var ErrIncomplete = errors.New("not every site could be restored")

// Recovery is the outcome of a disaster recovery.
type Recovery struct {
	Snapshot string
	Sites    []SiteResult
	Dropped  []string // in the database, but not in the restore point
	Deleted  []string // in the restore point, but deleted when its database was copied
}

// Recover rebuilds an empty data directory from a restore point ("latest" or an ID): the
// control database, then every site. newPublisher is called with the restored database.
// The manager needs no database or publisher of its own.
//
// The database gets its real name only at the end, so a recovery that was interrupted or could
// not restore every site can simply be run again. partial accepts failed sites; they can be
// restored from the panel later.
func (m *Manager) Recover(ctx context.Context, id, dbPath string, partial bool, log *slog.Logger, newPublisher func(*db.DB) (*publish.Publisher, error)) (*Recovery, error) {
	if _, err := os.Stat(dbPath); err == nil {
		return nil, fmt.Errorf("%s already exists; restore needs an empty data directory", dbPath)
	}
	if id == "latest" {
		ids, err := m.SnapshotIDs(ctx)
		if err != nil {
			return nil, err
		}
		if ids = m.notAhead(ids); len(ids) == 0 {
			return nil, errors.New("there is no restore point in storage")
		}
		id = ids[0]
	}
	snap, err := m.Snapshot(ctx, id)
	if err != nil {
		return nil, err
	}
	log.Info("restoring control database", "snapshot", id, "created_at", snap.CreatedAt.Format(time.RFC3339))
	staged := dbPath + ".restoring"
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(staged + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if err := m.recoverDB(ctx, snap.Control, staged); err != nil {
		return nil, fmt.Errorf("control database: %w", err)
	}
	d, err := db.Open(ctx, staged)
	if err != nil {
		return nil, err
	}
	closed := false
	defer func() {
		if !closed {
			d.Close()
		}
	}()
	// Nobody is signed in on the new machine, and nothing that was running still is.
	for _, q := range []string{`DELETE FROM sessions`, `DELETE FROM jobs WHERE state IN ('queued', 'running')`} {
		if _, err := d.W.ExecContext(ctx, q); err != nil {
			return nil, err
		}
	}
	pub, err := newPublisher(d)
	if err != nil {
		return nil, err
	}
	rec := &Recovery{Snapshot: id}
	existing, err := pub.List(ctx)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	failed := 0
	for _, sb := range snap.Sites {
		if !slices.ContainsFunc(existing, func(s publish.Site) bool { return s.ID == sb.ID }) {
			rec.Deleted = append(rec.Deleted, sb.Name)
			continue
		}
		keep[sb.ID] = true
		rep, err := m.restoreSite(ctx, pub, id, sb, false)
		if err != nil {
			failed++
			log.Error("site not restored", "site", sb.ID, "name", sb.Name, "error", err)
		} else {
			log.Info("site restored", "site", sb.ID, "name", sb.Name, "files", rep.Files)
		}
		rec.Sites = append(rec.Sites, SiteResult{Site: sb.ID, Name: sb.Name, Report: rep, Err: err})
	}
	if failed > 0 && !partial {
		return rec, ErrIncomplete
	}
	if rec.Dropped, err = pub.DropMissing(ctx, keep); err != nil {
		return rec, err
	}
	closed = true
	if err := d.Close(); err != nil { // also folds the write-ahead log into the file
		return rec, err
	}
	return rec, os.Rename(staged, dbPath)
}

func (m *Manager) recoverDB(ctx context.Context, a Archive, dbPath string) error {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(m.Dir, "recover-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	sealed := filepath.Join(tmp, "control.enc")
	if err := m.download(ctx, a, sealed); err != nil {
		return err
	}
	in, err := os.Open(sealed)
	if err != nil {
		return err
	}
	defer in.Close()
	packed, err := os.Create(filepath.Join(tmp, "control.gz"))
	if err != nil {
		return err
	}
	defer packed.Close()
	// Older restore points hold the database in the older format; both open, but where the
	// signed manifest says the copy was written in the bound format, the older one is refused.
	legacy, err := decryptFor(packed, in, m.master, PurposeDatabase, objectName(a.Key))
	if err != nil {
		return err
	}
	if legacy && a.Format == FormatBound {
		return &publish.Error{Code: "restore.archive_damaged", Params: map[string]any{"detail": "format"}}
	}
	if _, err := packed.Seek(0, io.SeekStart); err != nil {
		return err
	}
	gz, err := gzip.NewReader(packed)
	if err != nil {
		return err
	}
	part := dbPath + ".part"
	out, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, gz) // our own authenticated data: no size bomb to fear
	if err = errors.Join(err, out.Sync(), out.Close()); err != nil {
		os.Remove(part)
		return err
	}
	return os.Rename(part, dbPath)
}
