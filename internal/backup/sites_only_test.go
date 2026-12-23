package backup

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// After the server and its key are lost, a fresh installation with a new key gets every site
// back from the unencrypted site archives.
func TestRestoreSitesOnlyWithoutTheKey(t *testing.T) {
	f := newFx(t)
	a := f.site("a.example.com", "A1")
	b := f.site("b.example.com", "B1")
	f.backup()

	dir := t.TempDir()
	d, err := db.Open(ctx, filepath.Join(dir, "control", "zerostack.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	pub, err := publish.New(d, dir, "panel.example.org", time.UTC, quiet)
	if err != nil {
		t.Fatal(err)
	}
	newKey := bytes.Repeat([]byte{2}, 32)
	m := New(f.m.Store, "zs", d, pub, filepath.Join(dir, "control", "tmp"), newKey, quiet)

	// The new key cannot authenticate the restore point, and the normal restore refuses it.
	ids, _ := m.SnapshotIDs(ctx)
	if _, err := m.Snapshot(ctx, ids[0]); code(err) != "backup.wrong_key" {
		t.Fatalf("verified read under another key: %v", err)
	}

	plan, err := m.RestoreSitesOnly(ctx, "latest", pub, true)
	if err != nil || plan.Verified || len(plan.Sites) != 2 {
		t.Fatalf("dry run: %+v %v", plan, err)
	}
	if list, _ := pub.List(ctx); len(list) != 0 {
		t.Fatalf("dry run created sites: %v", list)
	}

	// A damaged archive fails only its own site.
	key := f.s3.Keys("zs/sites/" + b + "/")[0]
	good := bytes.Clone(f.s3.Objects[key])
	f.s3.Objects[key][20] ^= 1
	res, err := m.RestoreSitesOnly(ctx, "latest", pub, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Sites {
		if (s.Site == b) != (s.Err != nil) {
			t.Fatalf("site %s: %v", s.Site, s.Err)
		}
	}
	if f.html(pub, a) != "A1" {
		t.Fatal("content of the restored site")
	}
	got, err := pub.Get(ctx, a)
	if err != nil || got.Name != "a.example.com" || len(got.Domains) != 1 || got.Domains[0].Name != "a.example.com" || got.ExpiresOn != "2030-01-01" {
		t.Fatalf("restored site: %+v %v", got, err)
	}

	// Running it again finishes the failed site and leaves the restored one as it is.
	f.s3.Objects[key] = good
	res, err = m.RestoreSitesOnly(ctx, "latest", pub, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range res.Sites {
		if s.Err != nil {
			t.Fatalf("second run, site %s: %v", s.Site, s.Err)
		}
	}
	if f.html(pub, b) != "B1" {
		t.Fatal("content after the second run")
	}
	if list, _ := pub.List(ctx); len(list) != 2 {
		t.Fatalf("sites after two runs: %d", len(list))
	}
}
