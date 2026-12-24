package backup

import (
	"archive/zip"
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/diskfull"
	"github.com/badursun/zerostack-hosting-panel/internal/policy"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

// Keep is how many restore points are kept.
const Keep = 3

// safetyAge protects unreferenced objects from retention for a while.
const safetyAge = 24 * time.Hour

// Manager creates, lists, prunes and restores backups.
type Manager struct {
	Store  *S3
	Prefix string
	DB     *db.DB
	Pub    *publish.Publisher
	Dir    string // temporary files
	Log    *slog.Logger
	// AllowExternal permits restoring redirects to other hosts (the installation's policy).
	AllowExternal bool
	key           []byte // the older shared backup key: manifest MACs and older database copies
	master        []byte // ZEROSTACK_SECRET_KEY, for the per-purpose keys of new files
	olderFormat   bool   // tests: write the database copy as releases before the bound format did
	now           func() time.Time

	busy     sync.Mutex // one backup or restore at a time
	pins     sync.Map   // site id → generation being archived
	verified sync.Map   // archive key → when its bytes were last checked against the checksum
}

// New creates a manager; master is ZEROSTACK_SECRET_KEY.
func New(store *S3, prefix string, d *db.DB, pub *publish.Publisher, tmpDir string, master []byte, log *slog.Logger) *Manager {
	return &Manager{Store: store, Prefix: strings.Trim(prefix, "/"), DB: d, Pub: pub, Dir: tmpDir, Log: log,
		key: secrets.Derive(master, "backup"), master: master, now: time.Now}
}

// objectName is the last part of a storage key: what an encrypted file is bound to, so it opens
// under its own name whatever the storage prefix.
func objectName(key string) string {
	return key[strings.LastIndex(key, "/")+1:]
}

// ErrBusy means a backup or restore is already running.
var ErrBusy = &publish.Error{Code: "backup.busy"}

// Pinned protects generations being archived from garbage collection.
func (m *Manager) Pinned(site string) []int64 {
	if g, ok := m.pins.Load(site); ok {
		return []int64{g.(int64)}
	}
	return nil
}

// Archive identifies a stored file.
type Archive struct {
	Key    string `json:"key"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	// Format of an encrypted archive: "bound" for the per-purpose format. The signed manifest
	// records it, so a file in the older format is refused where a bound one was written.
	Format string `json:"format,omitempty"`
}

// SiteBackup is one site in a restore point.
type SiteBackup struct {
	ID string `json:"id"`
	publish.SiteMeta
	Archive     Archive  `json:"archive"`
	Fingerprint string   `json:"fingerprint"`
	Files       int      `json:"files"`
	Bytes       int64    `json:"bytes"`
	Dirs        []string `json:"dirs,omitempty"`
}

// Snapshot is a restore point.
type Snapshot struct {
	Format    int          `json:"format"`
	ID        string       `json:"id"`
	CreatedAt time.Time    `json:"created_at"`
	Version   string       `json:"zerostack"`
	Control   Archive      `json:"control"`
	Sites     []SiteBackup `json:"sites"`
}

// envelope authenticates the manifest: whoever can write to the bucket still cannot make the
// panel publish something else.
type envelope struct {
	MAC      string          `json:"mac"`
	Manifest json.RawMessage `json:"manifest"`
}

const snapshotLayout = "20060102T150405Z"

var snapshotID = regexp.MustCompile(`^\d{8}T\d{6}Z$`)

func (m *Manager) snapshotKey(id string) string {
	return m.Prefix + "/snapshots/" + id + "/manifest.json"
}
func (m *Manager) controlKey(id string) string {
	return m.Prefix + "/control/" + id + ".sqlite.gz.enc"
}
func (m *Manager) siteKey(site, fp string) string {
	return m.Prefix + "/sites/" + site + "/" + fp + ".zip"
}

func (m *Manager) mac(b []byte) string {
	h := hmac.New(sha256.New, m.key)
	h.Write([]byte("manifest\x00"))
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
}

// SiteError is why one site could not be backed up or restored.
type SiteError struct {
	Site string `json:"site"`
	Name string `json:"name"`
	// Code is what the panel translates; Detail is the technical text behind it.
	Code   string `json:"code"`
	Detail string `json:"detail"`
}

// ErrorCode turns a backup failure into a code the panel can translate.
func ErrorCode(err error) string {
	var pe *publish.Error
	var status *statusErr
	var netErr net.Error
	switch {
	case errors.As(err, &pe):
		return pe.Code
	case errors.Is(err, content.ErrMismatch), errors.Is(err, fs.ErrNotExist):
		return "backup.site_damaged"
	case diskfull.IsFull(err):
		return "disk_full"
	case errors.As(err, &status):
		denied, noBucket := Refused(err)
		if noBucket {
			return "backup.bucket_missing"
		}
		if denied {
			return "backup.storage_denied"
		}
		return "backup.storage"
	case errors.As(err, &netErr), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrNoObject):
		return "backup.storage"
	}
	return "internal"
}

// Result summarizes a run.
type Result struct {
	Snapshot      string
	Sites         int
	Uploaded      int
	UploadedBytes int64
	Errors        []SiteError
}

// Run makes one backup. The restore point exists only once its manifest was written, after
// everything it refers to was verified; a failed run leaves earlier restore points alone.
func (m *Manager) Run(ctx context.Context, trigger string) error {
	if !m.busy.TryLock() {
		return ErrBusy
	}
	defer m.busy.Unlock()
	bg := context.WithoutCancel(ctx)
	if _, err := m.DB.W.ExecContext(ctx, `UPDATE backup_runs SET state = 'interrupted', finished_at = ? WHERE state = 'running'`, m.now().UnixMilli()); err != nil {
		return err
	}
	row, err := m.DB.W.ExecContext(ctx, `INSERT INTO backup_runs (trigger, state, started_at) VALUES (?, 'running', ?)`, trigger, m.now().UnixMilli())
	if err != nil {
		return err
	}
	runID, err := row.LastInsertId()
	if err != nil {
		return err
	}
	res, err := m.run(ctx)
	state := "done"
	if err != nil {
		state = "failed"
		if len(res.Errors) == 0 {
			res.Errors = []SiteError{{Code: ErrorCode(err), Detail: err.Error()}}
		}
	}
	if res.Errors == nil {
		res.Errors = []SiteError{}
	}
	errs, _ := json.Marshal(res.Errors)
	if _, dbErr := m.DB.W.ExecContext(bg, `UPDATE backup_runs SET state = ?, finished_at = ?, snapshot = ?, sites = ?, uploaded = ?, uploaded_bytes = ?, errors = ?
		WHERE id = ?`, state, m.now().UnixMilli(), res.Snapshot, res.Sites, res.Uploaded, res.UploadedBytes, string(errs), runID); dbErr != nil && err == nil {
		return dbErr
	}
	if err != nil {
		return err
	}
	// The backup itself succeeded: a retention problem is logged and retried next time.
	if n, err := m.Prune(ctx); err != nil {
		m.Log.Error("backup retention failed", "error", err)
	} else {
		m.Log.Info("backup done", "snapshot", res.Snapshot, "sites", res.Sites, "uploaded", res.Uploaded, "bytes", res.UploadedBytes, "pruned", n)
	}
	return nil
}

func (m *Manager) run(ctx context.Context) (Result, error) {
	var res Result
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return res, err
	}
	work, err := os.MkdirTemp(m.Dir, "backup-*")
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(work)
	reader, err := content.OpenReader(m.Pub.Store().Root)
	if err != nil {
		return res, err
	}
	defer reader.Close()
	if err := m.forgetOtherStorage(ctx); err != nil {
		return res, err
	}
	id, err := m.nextID(ctx)
	if err != nil {
		return res, err
	}
	snap := Snapshot{Format: 1, ID: id, CreatedAt: m.now().UTC().Truncate(time.Second), Version: buildinfo.Version, Sites: []SiteBackup{}}
	dbCopy := filepath.Join(work, "control.sqlite")
	// Sites can be created while others are archived. Copy the database only when every site
	// in it has an archive, so that a recovery finds both.
	seen := map[string]bool{}
	for round := 0; ; round++ {
		list, err := m.Pub.List(ctx)
		if err != nil {
			return res, err
		}
		fresh := 0
		for _, s := range list {
			if seen[s.ID] {
				continue
			}
			seen[s.ID] = true
			fresh++
			if err := ctx.Err(); err != nil {
				return res, err
			}
			sb, sent, err := m.backupSite(ctx, reader, work, s.ID)
			if errors.Is(err, publish.ErrNotFound) {
				continue // deleted meanwhile
			}
			res.Sites++
			if err != nil {
				m.Log.Error("site backup failed", "site", s.ID, "error", err)
				res.Errors = append(res.Errors, SiteError{Site: s.ID, Name: s.Name, Code: ErrorCode(err), Detail: err.Error()})
				continue
			}
			if sent > 0 {
				res.Uploaded++
				res.UploadedBytes += sent
			}
			snap.Sites = append(snap.Sites, sb)
		}
		if round > 0 && fresh == 0 {
			break // the copy made in the last round contains no other site
		}
		if err := os.Remove(dbCopy); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return res, err
		}
		if err := m.DB.Snapshot(ctx, dbCopy); err != nil {
			return res, fmt.Errorf("control database: %w", err)
		}
	}
	if len(res.Errors) > 0 {
		return res, fmt.Errorf("%d of %d sites could not be backed up", len(res.Errors), res.Sites)
	}
	if snap.Control, err = m.backupControl(ctx, dbCopy, snap.ID); err != nil {
		return res, fmt.Errorf("control database: %w", err)
	}
	if err := m.commit(ctx, work, snap); err != nil {
		return res, fmt.Errorf("manifest: %w", err)
	}
	res.Snapshot = snap.ID
	return res, nil
}

// archiveVerifyEvery is how often an archive that is reused unchanged is downloaded and checked
// against its checksum: the size alone does not show that someone with access to the storage
// swapped it for other bytes of the same length.
const archiveVerifyEvery = 7 * 24 * time.Hour

// archiveUnchanged tells whether a reused archive still has its bytes. It downloads it only when
// it was not checked within archiveVerifyEvery (and once after the panel starts).
func (m *Manager) archiveUnchanged(ctx context.Context, a Archive, work string) (bool, error) {
	if at, ok := m.verified.Load(a.Key); ok && m.now().Sub(at.(time.Time)) < archiveVerifyEvery {
		return true, nil
	}
	path := filepath.Join(work, "verify-"+a.SHA256[:16]+".zip")
	defer os.Remove(path)
	sum, size, err := m.Store.GetFile(ctx, a.Key, path, a.Size)
	if errors.Is(err, ErrNoObject) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if sum != a.SHA256 || size != a.Size {
		m.verified.Delete(a.Key)
		return false, nil
	}
	m.verified.Store(a.Key, m.now())
	return true, nil
}

// nextID names a restore point after the current time, but always after the newest one in
// storage: two runs in one second or a clock that was set back must neither overwrite a
// restore point nor make the new one look like the oldest.
func (m *Manager) nextID(ctx context.Context) (string, error) {
	at := m.now().UTC()
	ids, err := m.SnapshotIDs(ctx)
	if err != nil {
		return "", err
	}
	if ids = m.notAhead(ids); len(ids) > 0 {
		newest, err := time.Parse(snapshotLayout, ids[0])
		if err != nil {
			return "", err
		}
		if next := newest.Add(time.Second); at.Before(next) {
			at = next
		}
	}
	return at.Format(snapshotLayout), nil
}

// forgetOtherStorage drops what is known about uploaded archives when the storage changed:
// they were uploaded to the previous one.
func (m *Manager) forgetOtherStorage(ctx context.Context) error {
	const key = "backup_archives_in"
	where := m.Store.Endpoint + "/" + m.Store.Bucket + "/" + m.Prefix
	return m.DB.Tx(ctx, func(t *sql.Tx) error {
		var known string
		if err := t.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&known); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if known == where {
			return nil
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM backup_archives`); err != nil {
			return err
		}
		_, err := t.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`, key, where, m.now().UnixMilli())
		return err
	})
}

// commit writes the manifest, which is what makes a restore point exist.
func (m *Manager) commit(ctx context.Context, work string, snap Snapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	b, err := json.Marshal(envelope{MAC: m.mac(raw), Manifest: raw})
	if err != nil {
		return err
	}
	path := filepath.Join(work, "manifest.json")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	_, err = m.put(ctx, m.snapshotKey(snap.ID), path, hex.EncodeToString(sum[:]))
	return err
}

// put uploads a file and confirms that it is there with the right size.
func (m *Manager) put(ctx context.Context, key, path, sum string) (Archive, error) {
	st, err := os.Stat(path)
	if err != nil {
		return Archive{}, err
	}
	if err := m.Store.PutFile(ctx, key, path, sum); err != nil {
		return Archive{}, err
	}
	size, err := m.Store.Size(ctx, key)
	if err != nil {
		return Archive{}, err
	}
	if size != st.Size() {
		return Archive{}, fmt.Errorf("storage has %d bytes of %s instead of %d", size, key, st.Size())
	}
	return Archive{Key: key, SHA256: sum, Size: size}, nil
}

// backupSite archives a site unless the same content is already in storage. sent is the
// number of bytes uploaded.
func (m *Manager) backupSite(ctx context.Context, reader *content.Reader, work, id string) (sb SiteBackup, sent int64, err error) {
	defer m.pins.Delete(id)
	p, err := m.Pub.Pin(ctx, id, func(gen int64) { m.pins.Store(id, gen) })
	if err != nil {
		return sb, 0, err
	}
	redirects := p.Index.Redirects
	if redirects == nil {
		redirects = []content.Redirect{}
	}
	minifyEnabled, minifyKeep, err := m.Pub.MinifySetting(ctx, id)
	if err != nil {
		return sb, 0, err
	}
	var ownerEmail, formsSettings, baseState, holdingPage string
	var ownerNotice, formsEnabled, maintenance int
	var maintenanceUntil int64
	if err := m.DB.W.QueryRowContext(ctx, `SELECT owner_email, owner_notice, forms_enabled, forms_settings, state, maintenance, maintenance_until, holding_page FROM sites WHERE id = ?`, id).
		Scan(&ownerEmail, &ownerNotice, &formsEnabled, &formsSettings, &baseState, &maintenance, &maintenanceUntil, &holdingPage); err != nil {
		return sb, 0, err
	}
	if strings.TrimSpace(formsSettings) == "" {
		formsSettings = "{}"
	}
	maintenanceActive := maintenance != 0 && (maintenanceUntil == 0 || m.now().UnixMilli() < maintenanceUntil)
	until := ""
	if maintenanceActive && maintenanceUntil > 0 {
		until = time.UnixMilli(maintenanceUntil).UTC().Format(time.RFC3339)
	}
	holdingRaw := json.RawMessage(nil)
	if strings.TrimSpace(holdingPage) != "" {
		holdingRaw = json.RawMessage(holdingPage)
	}
	sb = SiteBackup{ID: id, Fingerprint: publish.Fingerprint(p.Index.Files), Files: len(p.Index.Files), Dirs: p.Index.Dirs,
		SiteMeta: publish.SiteMeta{Name: p.Site.Name, State: baseState, OpensOn: p.Site.OpensOn, ExpiresOn: p.Site.ExpiresOn,
			Domains: []publish.DomainInput{}, Redirects: redirects, MinifyEnabled: minifyEnabled, MinifyKeep: minifyKeep,
			OwnerEmail: ownerEmail, OwnerNotice: ownerNotice != 0, FormsEnabled: formsEnabled != 0, FormsSettings: json.RawMessage(formsSettings),
			Maintenance: maintenanceActive, MaintenanceUntil: until, HoldingPage: holdingRaw}}
	for _, d := range p.Site.Domains {
		sb.Domains = append(sb.Domains, publish.DomainInput{Name: d.Name, Primary: d.Primary, Redirect: d.Redirect})
	}
	for _, e := range p.Index.Files {
		sb.Bytes += e.Size
	}
	key := m.siteKey(id, sb.Fingerprint)
	known := Archive{Key: key}
	err = m.DB.W.QueryRowContext(ctx, `SELECT sha256, size FROM backup_archives WHERE site_id = ? AND fingerprint = ?`, id, sb.Fingerprint).Scan(&known.SHA256, &known.Size)
	if err == nil {
		size, err := m.Store.Size(ctx, key)
		if err == nil && size == known.Size {
			same, verr := m.archiveUnchanged(ctx, known, work)
			if verr != nil {
				return sb, 0, verr
			}
			if same {
				sb.Archive = known
				return sb, 0, nil
			}
			// Changed in the storage behind our back: upload it again below.
			m.Log.Warn("a stored site archive no longer matches its checksum; uploading it again", "site", id)
		}
		if err != nil && !errors.Is(err, ErrNoObject) {
			return sb, 0, err
		}
	}
	path := filepath.Join(work, id+".zip")
	defer os.Remove(path)
	sum, err := writeArchive(ctx, reader, p.Index, path)
	if err != nil {
		return sb, 0, err
	}
	if sb.Archive, err = m.put(ctx, key, path, sum); err != nil {
		return sb, 0, err
	}
	m.verified.Store(key, m.now()) // just written: its bytes are the ones we checked
	_, err = m.DB.W.ExecContext(ctx, `INSERT INTO backup_archives (site_id, fingerprint, sha256, size) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET sha256 = excluded.sha256, size = excluded.size`, id, sb.Fingerprint, sum, sb.Archive.Size)
	return sb, sb.Archive.Size, err
}

// writeArchive packs the files of an index into a ZIP, checking every object's hash on the
// way: a damaged file must fail the backup instead of replacing a good copy.
func writeArchive(ctx context.Context, reader *content.Reader, ix *content.Index, path string) (string, error) {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	whole := sha256.New()
	zw := zip.NewWriter(io.MultiWriter(out, whole))
	zw.RegisterCompressor(zip.Deflate, func(w io.Writer) (io.WriteCloser, error) { return flate.NewWriter(w, 6) })
	for _, name := range slices.Sorted(maps.Keys(ix.Files)) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		e := ix.Files[name]
		method := zip.Store
		if policy.Compressible(e.Type) {
			method = zip.Deflate
		}
		w, err := zw.CreateHeader(&zip.FileHeader{Name: strings.TrimPrefix(name, "/"), Method: method, Modified: e.MTime.UTC()})
		if err != nil {
			return "", err
		}
		f, err := reader.OpenObject(ix.Site, e)
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		h := sha256.New()
		_, err = io.Copy(io.MultiWriter(w, h), f)
		f.Close()
		if err != nil {
			return "", fmt.Errorf("%s: %w", name, err)
		}
		if hex.EncodeToString(h.Sum(nil)) != e.SHA256 {
			return "", fmt.Errorf("%s: %w", name, content.ErrMismatch)
		}
	}
	if err := zw.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(whole.Sum(nil)), out.Close()
}

// backupControl stores a copy of the control database, encrypted.
func (m *Manager) backupControl(ctx context.Context, plain, id string) (Archive, error) {
	in, err := os.Open(plain)
	if err != nil {
		return Archive{}, err
	}
	defer in.Close()
	path := plain + ".gz.enc"
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return Archive{}, err
	}
	defer out.Close()
	h := sha256.New()
	// Bound to its purpose and its file name, so no other encrypted file can stand in for it.
	var enc io.WriteCloser
	if m.olderFormat {
		enc, err = encrypt(io.MultiWriter(out, h), m.key)
	} else {
		enc, err = encryptFor(io.MultiWriter(out, h), m.master, PurposeDatabase, objectName(m.controlKey(id)))
	}
	if err != nil {
		return Archive{}, err
	}
	gz := gzip.NewWriter(enc)
	if _, err := io.Copy(gz, in); err != nil {
		return Archive{}, err
	}
	if err := errors.Join(gz.Close(), enc.Close(), out.Close()); err != nil {
		return Archive{}, err
	}
	a, err := m.put(ctx, m.controlKey(id), path, hex.EncodeToString(h.Sum(nil)))
	if err == nil && !m.olderFormat {
		a.Format = FormatBound
	}
	return a, err
}
