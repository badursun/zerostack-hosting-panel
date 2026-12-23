package publish

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestGCRestoreRaceKeepsTheRestoredSite(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	ix, _, err := f.p.CurrentIndex(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	fp := Fingerprint(ix.Files)

	z := filepath.Join(t.TempDir(), "backup.zip")
	out, err := os.Create(z)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(out)
	var total int64
	for pth, e := range ix.Files {
		b, err := os.ReadFile(f.p.store.ObjectFile(s.ID, e.SHA256))
		if err != nil {
			t.Fatal(err)
		}
		fw, err := w.Create(strings.TrimPrefix(pth, "/"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(b); err != nil {
			t.Fatal(err)
		}
		total += e.Size
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	if err := f.p.SetState(ctx, s.ID, "suspended"); err != nil {
		t.Fatal(err)
	}
	if err := f.p.Delete(ctx, s.ID, "Alpha"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(time.Hour)

	gcDone := make(chan error, 1)
	var once sync.Once
	f.p.store.SyncObserver = func(kind, target string) {
		once.Do(func() {
			go func() {
				_, err := f.p.GC(ctx, 10*time.Minute, nil)
				gcDone <- err
			}()
			// Give the collector time to read the deleted row and wait for the site lock.
			time.Sleep(200 * time.Millisecond)
		})
	}
	defer func() { f.p.store.SyncObserver = nil }()

	if err := os.RemoveAll(filepath.Join(f.p.store.SiteRoot(s.ID), "objects")); err != nil {
		t.Fatal(err)
	}
	_, err = f.p.Restore(ctx, RestoreInput{
		ID: s.ID, ZipPath: z, Fingerprint: fp, Bytes: total, Source: "backup",
		Meta: &SiteMeta{
			Name: "Alpha", State: "active", OpensOn: "2026-12-17", ExpiresOn: "2027-12-17",
			Domains: []DomainInput{{Name: "alpha.example.com", Primary: true}},
		},
	})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if err := <-gcDone; err != nil {
		t.Fatalf("gc: %v", err)
	}
	got, err := f.p.Get(ctx, s.ID)
	if err != nil {
		t.Fatalf("restored site: %v", err)
	}
	if got.State == "deleted" {
		t.Fatalf("restored site was left deleted: %+v", got)
	}
	if _, err := os.Stat(f.p.store.SiteRoot(s.ID)); err != nil {
		t.Fatalf("restored site directory was removed: %v", err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Alpha") {
		t.Fatalf("restored site response: %d %q", rec.Code, rec.Body.String())
	}
}
