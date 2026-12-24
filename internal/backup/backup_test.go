package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
	"github.com/badursun/zerostack-hosting-panel/internal/s3fake"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

var (
	ctx    = context.Background()
	quiet  = slog.New(slog.NewTextHandler(io.Discard, nil))
	master = bytes.Repeat([]byte{1}, 32)
)

type fx struct {
	t   *testing.T
	dir string
	d   *db.DB
	p   *publish.Publisher
	m   *Manager
	s3  *s3fake.Server
	now time.Time
}

func newFx(t *testing.T) *fx {
	f := &fx{t: t, dir: t.TempDir(), now: time.Now().UTC().Truncate(time.Second)}
	f.s3 = s3fake.New(t, func() time.Time { return f.now })
	f.setup(&S3{Endpoint: f.s3.URL, Region: "auto", Bucket: s3fake.Bucket, AccessKey: "a", SecretKey: "s"})
	return f
}

func (f *fx) setup(store *S3) {
	d, err := db.Open(ctx, filepath.Join(f.dir, "control", "zerostack.db"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { d.Close() })
	f.d = d
	if f.p, err = publish.New(d, f.dir, "panel.example.org", time.UTC, quiet); err != nil {
		f.t.Fatal(err)
	}
	f.m = New(store, "zs", d, f.p, filepath.Join(f.dir, "control", "tmp"), master, quiet)
	f.m.now = func() time.Time { return f.now }
}

func (f *fx) zip(html string) string {
	path := filepath.Join(f.t.TempDir(), "s.zip")
	out, _ := os.Create(path)
	z := zip.NewWriter(out)
	for name, body := range map[string]string{"index.html": html, "css/site.css": strings.Repeat("body{margin:0}\n", 200), "img/a.png": "png"} {
		w, _ := z.Create(name)
		io.WriteString(w, body)
	}
	z.Close()
	out.Close()
	return path
}

func (f *fx) site(domain, html string) string {
	f.t.Helper()
	s, _, err := f.p.Create(ctx, publish.CreateInput{Name: domain, Domain: domain, ExpiresOn: "2030-01-01", ZipPath: f.zip(html)})
	if err != nil {
		f.t.Fatal(err)
	}
	return s.ID
}

// backup runs the next day's backup and returns the site archives it uploaded.
func (f *fx) backup() []string {
	f.t.Helper()
	f.now = f.now.Add(25 * time.Hour)
	f.s3.Puts = nil
	if err := f.m.Run(ctx, "schedule"); err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, k := range f.s3.Puts {
		if strings.HasPrefix(k, "zs/sites/") {
			out = append(out, k)
		}
	}
	return out
}

func (f *fx) html(p *publish.Publisher, id string) string {
	f.t.Helper()
	ix, _, err := p.CurrentIndex(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	b, err := os.ReadFile(p.Store().ObjectFile(id, ix.Files["/index.html"].SHA256))
	if err != nil {
		f.t.Fatal(err)
	}
	return string(b)
}

func code(err error) string {
	var e *publish.Error
	if errors.As(err, &e) {
		return e.Code
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestDailyBackupsAndRetention(t *testing.T) {
	f := newFx(t)
	a, b := f.site("a.example.com", "A1"), f.site("b.example.com", "B1")
	f.s3.Objects["other/file"] = []byte("x") // another application's data
	f.s3.Objects["zs/sites/notes.txt"] = []byte("x")

	if up := f.backup(); len(up) != 2 {
		t.Fatalf("day 1 uploaded %v", up)
	}
	firstA := f.s3.Keys("zs/sites/" + a + "/")[0]
	f.p.DeployContent(ctx, a, f.zip("A2"), "replace", "")
	if up := f.backup(); len(up) != 1 || !strings.Contains(up[0], a) {
		t.Fatalf("day 2 uploaded %v", up)
	}
	if up := f.backup(); len(up) != 0 {
		t.Fatalf("day 3 uploaded %v", up)
	}
	if !slices.Contains(f.s3.Keys(""), firstA) {
		t.Fatal("archive deleted while a restore point needs it")
	}
	// Day 4: the first restore point goes, with the archive only it referred to.
	plan := func() PrunePlan {
		f.now = f.now.Add(25 * time.Hour)
		defer func() { f.now = f.now.Add(-25 * time.Hour) }()
		p, err := f.m.Plan(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := plan(); len(p.Manifests)+len(p.Objects) != 0 {
		t.Fatalf("premature plan: %+v", p)
	}
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	if len(ids) != Keep || len(f.s3.Keys("zs/control/")) != Keep {
		t.Fatalf("restore points: %v, control: %v", ids, f.s3.Keys("zs/control/"))
	}
	keys := f.s3.Keys("")
	if slices.Contains(keys, firstA) {
		t.Fatal("unreferenced archive kept")
	}
	if len(f.s3.Keys("zs/sites/"+b+"/")) != 1 {
		t.Fatal("unchanged site lost its day-1 archive")
	}
	if !slices.Contains(keys, "other/file") || !slices.Contains(keys, "zs/sites/notes.txt") {
		t.Fatal("foreign objects deleted")
	}
	// The unchanged site is restorable from the oldest point although day 1 is gone.
	f.p.DeployContent(ctx, b, f.zip("broken"), "replace", "")
	res, err := f.m.Restore(ctx, ids[Keep-1], []string{b}, false)
	if err != nil || res[0].Err != nil || f.html(f.p, b) != "B1" {
		t.Fatalf("restore: %+v %v", res, err)
	}
	rel, _ := f.p.Releases(ctx, b)
	if rel[0].Reason != "restore" || rel[0].Source != ids[Keep-1] {
		t.Fatalf("release: %+v", rel[0])
	}
}

func TestFailedRunCommitsNothing(t *testing.T) {
	f := newFx(t)
	a, b := f.site("a.example.com", "A1"), f.site("b.example.com", "B1")
	f.backup()
	before, _ := f.m.SnapshotIDs(ctx)

	// One site's file is damaged on disk: the others are uploaded, no restore point appears.
	f.p.DeployContent(ctx, a, f.zip("A2"), "replace", "")
	f.p.DeployContent(ctx, b, f.zip("B2"), "replace", "")
	ix, _, _ := f.p.CurrentIndex(ctx, a)
	obj := f.p.Store().ObjectFile(a, ix.Files["/index.html"].SHA256)
	os.Chmod(obj, 0o644)
	os.WriteFile(obj, []byte("XX"), 0o644)
	f.now = f.now.Add(25 * time.Hour)
	if err := f.m.Run(ctx, "manual"); err == nil {
		t.Fatal("damaged site backed up")
	}
	after, _ := f.m.SnapshotIDs(ctx)
	if !slices.Equal(before, after) || len(f.s3.Keys("zs/sites/"+b+"/")) != 2 {
		t.Fatalf("after failure: %v → %v", before, after)
	}
	var state, errs string
	f.d.R.QueryRow(`SELECT state, errors FROM backup_runs ORDER BY id DESC LIMIT 1`).Scan(&state, &errs)
	if state != "failed" || !strings.Contains(errs, a) || !strings.Contains(errs, `"code":"backup.site_damaged"`) || strings.Contains(errs, b) {
		t.Fatalf("run: %s %s", state, errs)
	}
	// Repaired: the next run reuses what was already uploaded.
	os.WriteFile(obj, []byte("A2"), 0o644)
	if up := f.backup(); len(up) != 1 || !strings.Contains(up[0], a) {
		t.Fatalf("retry uploaded %v", up)
	}

	// Storage refusing the control database also means no restore point.
	before, _ = f.m.SnapshotIDs(ctx)
	f.s3.Fail = func(method, key string) int {
		if method == http.MethodPut && strings.HasPrefix(key, "zs/control/") {
			return http.StatusForbidden
		}
		return 0
	}
	f.now = f.now.Add(25 * time.Hour)
	if err := f.m.Run(ctx, "manual"); err == nil {
		t.Fatal("run without control database succeeded")
	}
	f.s3.Fail = nil
	if after, _ = f.m.SnapshotIDs(ctx); !slices.Equal(before, after) {
		t.Fatal("restore point without control database")
	}
}

func TestUploadIsRetried(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	failures := 0
	f.s3.Fail = func(method, key string) int {
		if method == http.MethodPut && failures < 2 {
			failures++
			return http.StatusServiceUnavailable
		}
		return 0
	}
	if up := f.backup(); len(up) != 1 || failures != 2 {
		t.Fatalf("uploaded %v after %d failures", up, failures)
	}
}

func TestTamperedStorage(t *testing.T) {
	f := newFx(t)
	a, b := f.site("a.example.com", "A1"), f.site("b.example.com", "B1")
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	key := f.s3.Keys("zs/sites/" + a + "/")[0]
	f.s3.Objects[key][10] ^= 1
	f.p.DeployContent(ctx, b, f.zip("B2"), "replace", "")
	res, err := f.m.Restore(ctx, ids[0], []string{a, b, "s_unknown"}, false)
	if err != nil || code(res[0].Err) != "restore.archive_damaged" || res[1].Err != nil || code(res[2].Err) != "restore.site_missing" {
		t.Fatalf("results: %+v %v", res, err)
	}
	if f.html(f.p, b) != "B1" || f.html(f.p, a) != "A1" {
		t.Fatal("wrong content after restore")
	}
	// A manifest edited in the bucket is refused, and retention then deletes nothing.
	mk := f.m.snapshotKey(ids[0])
	f.s3.Objects[mk] = bytes.Replace(f.s3.Objects[mk], []byte("a.example.com"), []byte("x.example.com"), 1)
	if _, err := f.m.Snapshot(ctx, ids[0]); code(err) != "backup.wrong_key" {
		t.Fatalf("edited manifest: %v", err)
	}
	if n, err := f.m.Prune(ctx); err == nil || n != 0 {
		t.Fatalf("pruned %d with an unreadable restore point: %v", n, err)
	}
}

func TestRestoreMetadataAndDeletedSite(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	f.p.SetRedirects(ctx, a, []content.Redirect{{From: "/old", To: "/", Code: 301}}, false)
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	restore := func(meta bool) error {
		res, err := f.m.Restore(ctx, ids[0], []string{a}, meta)
		if err != nil {
			t.Fatal(err)
		}
		return res[0].Err
	}

	name := "Renamed"
	f.p.UpdateDetails(ctx, a, publish.DetailsInput{Name: &name})
	f.p.SetRedirects(ctx, a, nil, false)
	if err := restore(false); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.p.Get(ctx, a); s.Name != "Renamed" {
		t.Fatal("content-only restore changed the name")
	}
	if err := restore(true); err != nil {
		t.Fatal(err)
	}
	s, _ := f.p.Get(ctx, a)
	if r, _ := f.p.Redirects(ctx, a); s.Name != "a.example.com" || len(r) != 1 {
		t.Fatalf("metadata: %+v %v", s, r)
	}

	// A deleted site comes back, unless its domain is in use by now.
	f.p.SetState(ctx, a, "suspended")
	if err := f.p.Delete(ctx, a, "a.example.com"); err != nil {
		t.Fatal(err)
	}
	if err := restore(false); code(err) != "restore.metadata_required" {
		t.Fatalf("deleted site without metadata: %v", err)
	}
	other := f.site("a.example.com", "squatter")
	if err := restore(true); code(err) != "domain.taken" {
		t.Fatalf("domain in use: %v", err)
	}
	f.p.SetState(ctx, other, "suspended")
	f.p.Delete(ctx, other, "a.example.com")
	if err := restore(true); err != nil || f.html(f.p, a) != "A1" {
		t.Fatalf("deleted site: %v", err)
	}
	if s, err := f.p.Get(ctx, a); err != nil || s.State != "active" || s.PrimaryDomain() != "a.example.com" {
		t.Fatalf("restored site: %+v %v", s, err)
	}
}

func TestDisasterRecovery(t *testing.T) {
	f := newFx(t)
	a, b := f.site("a.example.com", "A1"), f.site("b.example.com", "B1")
	f.p.DeployContent(ctx, b, f.zip("B2"), "replace", "")
	f.d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('public_pages_language', 'tr', 0)`)
	if _, err := f.d.W.Exec(`INSERT INTO admin (id, username, password_hash, password_changed_at, created_at) VALUES (1, 'admin', 'hash-of-the-old-password', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	f.backup()

	// A new, empty machine.
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "control", "zerostack.db")
	m := New(f.m.Store, "zs", nil, nil, filepath.Join(dir, "control", "tmp"), master, quiet)
	var d2 *publish.Publisher
	newPub := func(d *db.DB) (*publish.Publisher, error) {
		var err error
		d2, err = publish.New(d, dir, "panel.example.org", time.UTC, quiet)
		return d2, err
	}
	wrong := New(f.m.Store, "zs", nil, nil, filepath.Join(dir, "tmp2"), bytes.Repeat([]byte{2}, 32), quiet)
	if _, err := wrong.Recover(ctx, "latest", dbPath, false, quiet, newPub); code(err) != "backup.wrong_key" {
		t.Fatalf("wrong key: %v", err)
	}
	rec, err := m.Recover(ctx, "latest", dbPath, false, quiet, newPub)
	if err != nil || len(rec.Sites) != 2 || len(rec.Dropped) != 0 {
		t.Fatalf("recover: %+v %v", rec, err)
	}
	for _, r := range rec.Sites {
		if r.Err != nil {
			t.Fatalf("%s: %v", r.Site, r.Err)
		}
	}
	// Reopened like the control process would.
	d, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p, _ := publish.New(d, dir, "panel.example.org", time.UTC, quiet)
	if f.html(p, a) != "A1" || f.html(p, b) != "B2" {
		t.Fatal("content after recovery")
	}
	var lang string
	d.R.QueryRow(`SELECT value FROM settings WHERE key = 'public_pages_language'`).Scan(&lang)
	if lang != "tr" {
		t.Fatal("settings not recovered")
	}
	var hash string
	d.R.QueryRow(`SELECT password_hash FROM admin WHERE username = 'admin'`).Scan(&hash)
	if hash != "hash-of-the-old-password" {
		t.Fatal("the administrator and the password are not recovered")
	}
	if b, err := os.ReadFile(filepath.Join(dir, "content", "manifest.json")); err != nil || !strings.Contains(string(b), "b.example.com") {
		t.Fatalf("manifest: %v", err)
	}
	if _, err := m.Recover(ctx, "latest", dbPath, false, quiet, newPub); err == nil {
		t.Fatal("recovery overwrote an existing installation")
	}
}

// Two backups in one second, and one after the clock was set back, are the newest restore
// points and overwrite nothing.
func TestSnapshotOrderSurvivesTheClock(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	run := func(html string) string {
		t.Helper()
		f.p.DeployContent(ctx, a, f.zip(html), "replace", "")
		if err := f.m.Run(ctx, "manual"); err != nil {
			t.Fatal(err)
		}
		ids, _ := f.m.SnapshotIDs(ctx)
		return ids[0]
	}
	first, second := run("A2"), run("A3") // the test clock stands still
	f.now = f.now.Add(-48 * time.Hour)
	third := run("A4")
	if ids, _ := f.m.SnapshotIDs(ctx); !slices.Equal(ids, []string{third, second, first}) {
		t.Fatalf("order: %v, want %s %s %s", ids, third, second, first)
	}
	run("A5")
	ids, _ := f.m.SnapshotIDs(ctx)
	f.p.DeployContent(ctx, a, f.zip("live"), "replace", "")
	if res, err := f.m.Restore(ctx, ids[0], []string{a}, false); err != nil || res[0].Err != nil || f.html(f.p, a) != "A5" {
		t.Fatalf("newest restore point: %+v %v", res, err)
	}
}

// A site created while the others are archived is in the restore point too.
func TestSiteCreatedDuringBackup(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	created := false
	f.s3.Fail = func(method, key string) int {
		if method == http.MethodPut && strings.HasPrefix(key, "zs/sites/") && !created {
			created = true
			f.site("late.example.com", "L1")
		}
		return 0
	}
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	if s, err := f.m.Snapshot(ctx, ids[0]); err != nil || len(s.Sites) != 2 {
		t.Fatalf("sites: %+v %v", s, err)
	}
}

func TestChangedStorageGetsEverything(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	f.backup()
	f.m.Prefix = "other"
	f.now = f.now.Add(time.Hour)
	// Same key and size in the new place, but not our archive.
	old := f.s3.Keys("zs/sites/")[0]
	planted := strings.Replace(old, "zs/", "other/", 1)
	f.s3.Objects[planted] = bytes.Repeat([]byte{0}, len(f.s3.Objects[old]))
	if err := f.m.Run(ctx, "manual"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.s3.Objects[planted], f.s3.Objects[old]) {
		t.Fatal("an unknown object was taken for the archive")
	}
}

func TestRecoveryCanBeRepeated(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	f.site("b.example.com", "B1")
	f.backup()
	key := f.s3.Keys("zs/sites/" + a + "/")[0]
	good := bytes.Clone(f.s3.Objects[key])
	f.s3.Objects[key][20] ^= 1

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "control", "zerostack.db")
	m := New(f.m.Store, "zs", nil, nil, filepath.Join(dir, "control", "tmp"), master, quiet)
	newPub := func(d *db.DB) (*publish.Publisher, error) {
		return publish.New(d, dir, "panel.example.org", time.UTC, quiet)
	}
	rec, err := m.Recover(ctx, "latest", dbPath, false, quiet, newPub)
	if !errors.Is(err, ErrIncomplete) || len(rec.Sites) != 2 {
		t.Fatalf("damaged archive: %+v %v", rec, err)
	}
	if _, err := os.Stat(dbPath); err == nil {
		t.Fatal("an incomplete recovery looks finished")
	}
	f.s3.Objects[key] = good
	if _, err := m.Recover(ctx, "latest", dbPath, false, quiet, newPub); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	d, err := db.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	p, _ := newPub(d)
	if f.html(p, a) != "A1" {
		t.Fatal("content after the second attempt")
	}
}

func TestRestoreKeepsRedirectPolicy(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	f.p.SetRedirects(ctx, a, []content.Redirect{{From: "/x", To: "https://elsewhere.example/", Code: 301}}, true)
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	res, _ := f.m.Restore(ctx, ids[0], []string{a}, true)
	if code(res[0].Err) != "redirect.external_disabled" {
		t.Fatalf("external redirect restored against the policy: %v", res[0].Err)
	}
	f.m.AllowExternal = true
	if res, _ = f.m.Restore(ctx, ids[0], []string{a}, true); res[0].Err != nil {
		t.Fatal(res[0].Err)
	}
}

// Nothing readable about the installation leaves it unencrypted except the site files.
func TestControlSnapshotIsEncrypted(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	// A plain setting and a stored secret (mail password, cloud token, ...) must both stay
	// out of every uploaded object in plaintext.
	f.d.W.Exec(`INSERT INTO settings (key, value, updated_at) VALUES ('canary', 'canary-value-123', 0)`)
	const secretCanary = "canary-secret-9b2e4d"
	box := secrets.NewBox(master, f.d.W, f.d.R)
	if err := box.Set(ctx, "mail.smtp.password", secretCanary); err != nil {
		t.Fatal(err)
	}
	f.backup()
	for k, b := range f.s3.Objects {
		if bytes.Contains(b, []byte("canary-value-123")) || bytes.Contains(b, []byte(secretCanary)) || bytes.Contains(b, []byte("SQLite format")) {
			t.Fatalf("%s contains plain database or secret content", k)
		}
	}
}

// Example signatures published in the S3 API documentation (Signature Version 4).
func TestSignatureVectors(t *testing.T) {
	c := &S3{Region: "us-east-1", AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	for query, want := range map[string]string{
		"lifecycle=":          "fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543",
		"max-keys=2&prefix=J": "34b48302e7b5fa45bde8084f4b7868a86f0a534bc59db6670ed5711ef69dc6f7",
	} {
		req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/?"+query, nil)
		c.sign(req, http.MethodGet, "examplebucket.s3.amazonaws.com", "/", query, emptySHA, "20130524T000000Z")
		if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, "Signature="+want) {
			t.Errorf("%s: %s", query, got)
		}
	}
}

func TestBackupCarriesOwnerAndFormsFields(t *testing.T) {
	f := newFx(t)
	id := f.site("owner.example.com", "A1")
	const settings = `{"recipients":["owner@example.com"],"retention_days":7}`
	if _, err := f.d.W.Exec(`UPDATE sites SET owner_email = ?, owner_notice = 1, forms_enabled = 1, forms_settings = ? WHERE id = ?`,
		"owner@example.com", settings, id); err != nil {
		t.Fatal(err)
	}
	f.backup()
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) == 0 {
		t.Fatalf("snapshots: %v %v", ids, err)
	}
	snap, err := f.m.Snapshot(ctx, ids[0])
	if err != nil || len(snap.Sites) != 1 {
		t.Fatalf("snapshot: %+v %v", snap, err)
	}
	meta := snap.Sites[0].SiteMeta
	if meta.OwnerEmail != "owner@example.com" || !meta.OwnerNotice || !meta.FormsEnabled || string(meta.FormsSettings) != settings {
		t.Fatalf("snapshot metadata: %+v", meta)
	}
	if _, err := f.d.W.Exec(`UPDATE sites SET owner_email = '', owner_notice = 0, forms_enabled = 0, forms_settings = '{}' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}
	if res, err := f.m.Restore(ctx, ids[0], []string{id}, true); err != nil || res[0].Err != nil {
		t.Fatalf("restore: %+v %v", res, err)
	}
	var owner, gotSettings string
	var notice, enabled int
	if err := f.d.R.QueryRow(`SELECT owner_email, owner_notice, forms_enabled, forms_settings FROM sites WHERE id = ?`, id).
		Scan(&owner, &notice, &enabled, &gotSettings); err != nil {
		t.Fatal(err)
	}
	if owner != "owner@example.com" || notice != 1 || enabled != 1 || gotSettings != settings {
		t.Fatalf("restored metadata: %q %d %d %q", owner, notice, enabled, gotSettings)
	}
}

// D9: a restore point planted far in the future in the storage neither decides the next names
// nor the newest point, and retention still runs.
func TestFutureRestorePointIsIgnored(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	f.s3.Objects["zs/snapshots/99991231T235959Z/manifest.json"] = []byte("x")
	f.backup()
	f.p.DeployContent(ctx, a, f.zip("A2"), "replace", "")
	f.backup()
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) != 3 || ids[0] != "99991231T235959Z" {
		t.Fatalf("ids %v %v", ids, err)
	}
	latest, err := f.m.LatestSnapshotID(ctx)
	if err != nil || latest != ids[1] || !(ids[2] < ids[1]) {
		t.Fatalf("latest %q of %v: %v", latest, ids, err)
	}
	if _, err := f.m.Snapshot(ctx, latest); err != nil {
		t.Fatalf("newest real point unreadable: %v", err)
	}
	if _, err := f.m.Prune(ctx); err != nil {
		t.Fatalf("retention stopped by the planted point: %v", err)
	}
	res, err := f.m.Restore(ctx, latest, []string{a}, false)
	if err != nil || res[0].Err != nil || f.html(f.p, a) != "A2" {
		t.Fatalf("restore: %+v %v", res, err)
	}
}

// D9: an archive swapped in the storage for other bytes of the same size is found and uploaded
// again within a week, instead of being reused while the backup reports success.
func TestSwappedArchiveIsUploadedAgain(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	if up := f.backup(); len(up) != 1 {
		t.Fatalf("first run uploaded %v", up)
	}
	if up := f.backup(); len(up) != 0 {
		t.Fatalf("unchanged site uploaded again at once: %v", up)
	}
	key := f.s3.Keys("zs/sites/" + a + "/")[0]
	f.s3.Objects[key] = bytes.Repeat([]byte{0}, len(f.s3.Objects[key]))
	f.now = f.now.Add(archiveVerifyEvery)
	if up := f.backup(); len(up) != 1 || up[0] != key {
		t.Fatalf("swapped archive not uploaded again: %v", up)
	}
	ids, _ := f.m.SnapshotIDs(ctx)
	f.p.DeployContent(ctx, a, f.zip("live"), "replace", "")
	if res, err := f.m.Restore(ctx, ids[0], []string{a}, false); err != nil || res[0].Err != nil || f.html(f.p, a) != "A1" {
		t.Fatalf("restore after the swap: %+v %v", res, err)
	}
}

// Restore points written before the bound format sit beside newer ones: both kinds of database
// copy open, and a recovery from either works.
func TestRestorePointsInBothFormatsRecover(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	f.m.olderFormat = true
	f.backup()
	f.m.olderFormat = false
	f.site("b.example.com", "B1")
	f.backup()
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) != 2 {
		t.Fatalf("restore points %v %v", ids, err)
	}
	magics := map[string]bool{}
	for k, b := range f.s3.Objects {
		if strings.Contains(k, "/control/") {
			magics[string(b[:6])] = true
		}
	}
	if !magics[cryptMagic] || !magics[cryptMagicV2] {
		t.Fatalf("expected one database copy in each format, got %v", magics)
	}
	for i, id := range ids {
		dir := t.TempDir()
		m := New(f.m.Store, "zs", nil, nil, filepath.Join(dir, "control", "tmp"), master, quiet)
		rec, err := m.Recover(ctx, id, filepath.Join(dir, "control", "zerostack.db"), false, quiet, func(d *db.DB) (*publish.Publisher, error) {
			return publish.New(d, dir, "panel.example.org", time.UTC, quiet)
		})
		if err != nil || rec == nil || len(rec.Sites) == 0 {
			t.Fatalf("restore point %d (%s): %+v %v", i, id, rec, err)
		}
	}
}

// A restore point whose signed manifest says the database copy is in the bound format does not
// accept an older-format copy in its place, even one with matching checksum and size.
func TestBoundRestorePointRefusesOlderCopy(t *testing.T) {
	f := newFx(t)
	f.site("a.example.com", "A1")
	f.backup()
	ids, _ := f.m.SnapshotIDs(ctx)
	snap, err := f.m.Snapshot(ctx, ids[0])
	if err != nil || snap.Control.Format != FormatBound {
		t.Fatalf("manifest format %q %v", snap.Control.Format, err)
	}
	// An older-format copy put in its place, with the checksum and size the manifest would need.
	var old bytes.Buffer
	w, _ := encrypt(&old, f.m.key)
	w.Write([]byte("an older database copy"))
	w.Close()
	f.s3.Objects[snap.Control.Key] = old.Bytes()
	sum := sha256.Sum256(old.Bytes())
	a := snap.Control
	a.SHA256, a.Size = hex.EncodeToString(sum[:]), int64(old.Len())
	err = f.m.recoverDB(ctx, a, filepath.Join(t.TempDir(), "zerostack.db"))
	if code(err) != "restore.archive_damaged" {
		t.Fatalf("older copy in a bound restore point: %v", err)
	}
}
