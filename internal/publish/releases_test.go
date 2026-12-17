package publish

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

func TestReleasesAndRollback(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	if err := f.p.SetRedirects(ctx, s.ID, []content.Redirect{{From: "/old.asp", To: "/"}}, false); err != nil {
		t.Fatal(err)
	}
	_, fi, _ := f.p.ReadText(ctx, s.ID, "/index.html")
	if _, err := f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte("<h1>v3</h1>")); err != nil {
		t.Fatal(err)
	}
	list, err := f.p.Releases(ctx, s.ID)
	if err != nil || len(list) != 3 {
		t.Fatalf("releases: %v %+v", err, list)
	}
	if !list[0].Current || list[0].Reason != "edit" || list[0].Source != "/index.html" || list[2].Reason != "create" || list[2].Files != 2 {
		t.Fatalf("release rows: %+v", list)
	}

	// Roll back to the first release: content and redirects return, as a new release.
	gen, err := f.p.Rollback(ctx, s.ID, list[2].Generation)
	if err != nil || gen != 4 {
		t.Fatalf("rollback: %d %v", gen, err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>Alpha</h1>" {
		t.Fatalf("rolled back content: %q", rec.Body.String())
	}
	if rec := f.get("alpha.example.com", "/old.asp"); rec.Code != 404 {
		t.Fatalf("redirects of the first release (none) not restored: %d", rec.Code)
	}
	if r, _ := f.p.Redirects(ctx, s.ID); len(r) != 0 {
		t.Fatalf("stored redirects not restored: %v", r)
	}
	if _, err := f.p.Rollback(ctx, s.ID, gen); code(err) != "release.current" {
		t.Fatalf("rollback to current: %v", err)
	}
	if _, err := f.p.Rollback(ctx, s.ID, 999); code(err) != "release.not_found" {
		t.Fatalf("unknown release: %v", err)
	}
	// Undo the rollback.
	if _, err := f.p.Rollback(ctx, s.ID, 3); err != nil {
		t.Fatal(err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>v3</h1>" {
		t.Fatalf("undo: %q", rec.Body.String())
	}
	if rec := f.get("alpha.example.com", "/old.asp"); rec.Code != 301 {
		t.Fatalf("redirects of release 3 not restored: %d", rec.Code)
	}
}

func TestOnlyTheNewestReleasesAreKept(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	for i := range RetainReleases + 3 {
		_, fi, _ := f.p.ReadText(ctx, s.ID, "/index.html")
		if _, err := f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte{byte('a' + i)}); err != nil {
			t.Fatal(err)
		}
	}
	ageAll(t, f, s.ID)
	st, err := f.p.GC(ctx, 10*time.Minute, nil)
	if err != nil || st.Indexes != 4 {
		t.Fatalf("gc: %+v %v", st, err)
	}
	list, _ := f.p.Releases(ctx, s.ID)
	if len(list) != RetainReleases {
		t.Fatalf("listed %d releases", len(list))
	}
	for _, r := range list {
		if !r.Available {
			t.Fatalf("retained release %d lost its index", r.Generation)
		}
	}
	// The oldest retained release can still be restored after GC.
	oldest := list[len(list)-1].Generation
	if _, err := f.p.Rollback(ctx, s.ID, oldest); err != nil {
		t.Fatalf("rollback to oldest retained release after GC: %v", err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != string(rune('a'+oldest-2)) {
		t.Fatalf("content after rollback to %d: %q", oldest, rec.Body.String())
	}
	// Anything older is gone.
	if _, err := f.p.Rollback(ctx, s.ID, 1); code(err) != "release.not_found" {
		t.Fatalf("release beyond retention: %v", err)
	}
}

// ageAll makes every file of a site older than any grace period.
func ageAll(t *testing.T, f *fx, site string) {
	t.Helper()
	old := time.Now().Add(-24 * time.Hour)
	filepath.Walk(filepath.Join(f.dir, "content", "sites", site), func(p string, _ os.FileInfo, _ error) error {
		os.Chtimes(p, old, old)
		return nil
	})
	f.now = time.Now()
}
