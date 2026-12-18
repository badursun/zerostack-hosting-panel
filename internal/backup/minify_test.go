package backup

import (
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// A site with minification on archives its source files; restoring rebuilds the smaller served
// copies according to the setting, and the source comes back exactly.
func TestBackupRestoreWithMinification(t *testing.T) {
	f := newFx(t)
	const sourceHTML = "<!-- comment that should disappear --><p class=\"lead\">Hello <span>a</span> <span>b</span></p>"
	id := f.site("small.example.com", sourceHTML)
	plan, err := f.p.PlanMinify(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := f.p.SetMinify(ctx, id, plan.Generation, true, nil, t.TempDir(), func(publish.MinifyStep) {})
	if err != nil || !res.Enabled || res.Files == 0 {
		t.Fatalf("enable: %+v %v", res, err)
	}
	ix, _, err := f.p.CurrentIndex(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	serve := ix.Files["/css/site.css"].Serve
	if serve == nil || serve.SHA256 == ix.Files["/css/site.css"].SHA256 {
		t.Fatalf("fixture was not minified: %+v", ix.Files["/css/site.css"])
	}

	// The backup archives sources, not the served copy, and records the setting.
	if up := f.backup(); len(up) == 0 {
		t.Fatal("backup uploaded no site archive")
	}
	ids, err := f.m.SnapshotIDs(ctx)
	if err != nil || len(ids) == 0 {
		t.Fatalf("snapshots: %v %v", ids, err)
	}
	snap, err := f.m.Snapshot(ctx, ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sites) != 1 || !snap.Sites[0].MinifyEnabled {
		t.Fatalf("snapshot setting: %+v", snap.Sites)
	}

	// Change the site, then restore the recorded source from the backup.
	if _, err := f.p.DeployContent(ctx, id, f.zip("changed source"), "replace", "site.zip"); err != nil {
		t.Fatal(err)
	}
	restored, err := f.m.Restore(ctx, ids[0], []string{id}, false)
	if err != nil || len(restored) != 1 || restored[0].Err != nil {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if got := f.html(f.p, id); got != sourceHTML {
		t.Fatalf("restored source: %q", got)
	}
	ix, _, _ = f.p.CurrentIndex(ctx, id)
	restoredServe := ix.Files["/css/site.css"].Serve
	if restoredServe == nil || restoredServe.SHA256 == ix.Files["/css/site.css"].SHA256 {
		t.Fatalf("restore did not rebuild the served copy: %+v", ix.Files["/css/site.css"])
	}
	if enabled, err := f.p.MinifyEnabled(ctx, id); err != nil || !enabled {
		t.Fatalf("setting after restore: %v %v", enabled, err)
	}
	// Backing up again works with the rebuilt serve objects and reuses the archive of the same source.
	if up := f.backup(); len(up) != 0 {
		t.Fatalf("unchanged source uploaded another archive: %v", up)
	}

	// Turn it off; restoring a backup with metadata brings the setting and served copy back?
	// Metadata restore of an existing site is the path tested above; turning off simply serves source.
	ix, _, _ = f.p.CurrentIndex(ctx, id)
	if _, err := f.p.SetMinify(ctx, id, ix.Generation, false, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	restore2, err := f.m.Restore(ctx, ids[0], []string{id}, false)
	if err != nil || restore2[0].Err != nil {
		t.Fatalf("restore while off: %+v %v", restore2, err)
	}
	if ix, _, _ = f.p.CurrentIndex(ctx, id); ix.Files["/css/site.css"].Serve != nil {
		t.Fatal("restore turned minification on while the setting was off")
	}
}
