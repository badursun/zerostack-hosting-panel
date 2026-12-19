package backup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func testHoldingLogo() []byte {
	return append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, bytes.Repeat([]byte{5}, 32)...)
}

func TestBackupCarriesHoldingAndMaintenanceFields(t *testing.T) {
	f := newFx(t)
	id := f.site("a.example.com", "A1")
	logo, err := f.p.SaveHoldingLogo(ctx, testHoldingLogo())
	if err != nil {
		t.Fatal(err)
	}
	page := holding.Page{Template: holding.TemplateLogo, Title: "Back soon", Text: "Updates", Logo: &logo}
	if _, err := f.p.SetSiteHolding(ctx, id, false, page); err != nil {
		t.Fatal(err)
	}
	until := f.now.Truncate(time.Millisecond).Add(72 * time.Hour)
	if err := f.p.SetMaintenance(ctx, id, &until); err != nil {
		t.Fatal(err)
	}
	f.backup()
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) == 0 {
		t.Fatalf("snapshots: %v %v", ids, err)
	}
	snap, err := f.m.Snapshot(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sites) != 1 {
		t.Fatalf("sites: %+v", snap.Sites)
	}
	meta := snap.Sites[0].SiteMeta
	if !meta.Maintenance || meta.MaintenanceUntil != until.UTC().Format(time.RFC3339) || meta.State != "active" || !strings.Contains(string(meta.HoldingPage), `"Back soon"`) {
		t.Fatalf("holding metadata not backed up: %+v (%s)", meta, meta.HoldingPage)
	}
	// Change both settings, then bring the backup metadata back.
	if err := f.p.SetState(ctx, id, "active"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.SetSiteHolding(ctx, id, true, holding.Page{}); err != nil {
		t.Fatal(err)
	}
	res, err := f.m.Restore(ctx, ids[0], []string{id}, true)
	if err != nil || len(res) != 1 || res[0].Err != nil {
		t.Fatalf("restore: %+v %v", res, err)
	}
	s, err := f.p.Get(ctx, id)
	if err != nil || s.State != "maintenance" || s.MaintenanceUntil != until.UTC().Format(time.RFC3339) {
		t.Fatalf("site after metadata restore: %+v %v", s, err)
	}
	h, err := f.p.GetSiteHolding(ctx, id)
	if err != nil || h.UseDefault || h.Page.Title != "Back soon" || h.Page.Logo == nil || h.Page.Logo.SHA256 != logo.SHA256 {
		t.Fatalf("holding after metadata restore: %+v %v", h, err)
	}
}

func TestDisasterRecoveryRestoresHoldingLogo(t *testing.T) {
	f := newFx(t)
	id := f.site("a.example.com", "A1")
	logo, err := f.p.SaveHoldingLogo(ctx, testHoldingLogo())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.SetSiteHolding(ctx, id, false, holding.Page{Template: holding.TemplateLogo, Title: "Back soon", Logo: &logo}); err != nil {
		t.Fatal(err)
	}
	f.backup()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "control", "zerostack.db")
	m := New(f.m.Store, "zs", nil, nil, filepath.Join(dir, "control", "tmp"), master, quiet)
	rec, err := m.Recover(ctx, "latest", dbPath, false, quiet, func(d *db.DB) (*publish.Publisher, error) {
		return publish.New(d, dir, "panel.example.org", time.UTC, quiet)
	})
	if err != nil || rec == nil || len(rec.Sites) != 1 || rec.Sites[0].Err != nil {
		t.Fatalf("recover: %+v %v", rec, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "content", "sites", holding.StoreSite, "objects", logo.SHA256)); err != nil {
		t.Fatalf("holding logo not restored into the content store: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "content", "manifest.json"))
	if err != nil || !strings.Contains(string(b), logo.SHA256) || !strings.Contains(string(b), "Back soon") {
		t.Fatalf("restored manifest: %v %s", err, b)
	}
}
