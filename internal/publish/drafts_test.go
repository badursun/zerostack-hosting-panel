package publish

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

func TestDraftEditsStayOutOfLive(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	d, err := f.p.CreateDraft(ctx, s.ID, "sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if d.State != DraftOpen || d.BaseGeneration != s.Generation || !d.ExpiresAt.Equal(d.UpdatedAt.Add(DraftTTL)) {
		t.Fatalf("draft: %+v", d)
	}
	if _, err := f.p.CreateDraft(ctx, s.ID, "sess-1"); code(err) != "draft.exists" {
		t.Fatalf("second draft of a session: %s", code(err))
	}
	dt := Target{Site: s.ID, Draft: d.ID}
	if _, err := f.p.WriteFileIn(ctx, dt, "/new.html", "", []byte("<p>new</p>")); err != nil {
		t.Fatal(err)
	}
	_, fi, _ := f.p.ReadTextIn(ctx, dt, "/index.html")
	if _, err := f.p.WriteFileIn(ctx, dt, "/index.html", fi.ETag, []byte("<h1>Draft</h1>")); err != nil {
		t.Fatal(err)
	}
	if err := f.p.RemoveIn(ctx, dt, "/css/site.css"); err != nil {
		t.Fatal(err)
	}
	// Live is untouched: same generation, same content, nothing new served.
	if cur, _ := f.p.Get(ctx, s.ID); cur.Generation != s.Generation {
		t.Fatalf("live generation moved: %d", cur.Generation)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>Alpha</h1>" {
		t.Fatalf("live serves the draft: %q", rec.Body.String())
	}
	if rec := f.get("alpha.example.com", "/new.html"); rec.Code != 404 {
		t.Fatalf("draft file served live: %d", rec.Code)
	}
	if text, _, err := f.p.ReadTextIn(ctx, dt, "/index.html"); err != nil || text != "<h1>Draft</h1>" {
		t.Fatalf("draft read: %q %v", text, err)
	}
	changes, err := f.p.DraftChanges(ctx, s.ID, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []DraftChange{{Path: "/css/site.css", Kind: "deleted", Size: int64(len(bigCSS))}, {Path: "/index.html", Kind: "changed", Size: 14, Before: 14}, {Path: "/new.html", Kind: "created", Size: 10}}
	if len(changes) != len(want) {
		t.Fatalf("changes: %+v", changes)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("change %d: %+v, want %+v", i, changes[i], want[i])
		}
	}
	// A draft of another site is not reachable through this one.
	b := f.create("Beta", "beta.example.com")
	if _, _, err := f.p.ReadTextIn(ctx, Target{Site: b.ID, Draft: d.ID}, "/index.html"); code(err) != "draft.not_found" {
		t.Fatalf("cross-site draft: %s", code(err))
	}

	gen, err := f.p.PublishDraft(ctx, s.ID, d.ID, "agent · sess-1")
	if err != nil {
		t.Fatal(err)
	}
	if gen != s.Generation+1 {
		t.Fatalf("published generation %d", gen)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>Draft</h1>" {
		t.Fatalf("published: %q", rec.Body.String())
	}
	if got, _ := f.p.GetDraft(ctx, d.ID); got.State != DraftPublished || got.PublishedGeneration != gen {
		t.Fatalf("after publish: %+v", got)
	}
	if _, err := f.p.WriteFileIn(ctx, dt, "/x.html", "", []byte("x")); code(err) != "draft.closed" {
		t.Fatalf("write to a published draft: %s", code(err))
	}
	// Rollback works as for any release.
	if _, err := f.p.Rollback(ctx, s.ID, s.Generation); err != nil {
		t.Fatal(err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>Alpha</h1>" {
		t.Fatalf("after rollback: %q", rec.Body.String())
	}
}

func TestPublishDraftRefusesWhenLiveChanged(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	d, err := f.p.CreateDraft(ctx, s.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFileIn(ctx, Target{Site: s.ID, Draft: d.ID}, "/a.html", "", []byte("a")); err != nil {
		t.Fatal(err)
	}
	// Someone changes live meanwhile.
	if _, err := f.p.WriteFile(ctx, s.ID, "/live.html", "", []byte("live")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.PublishDraft(ctx, s.ID, d.ID, "agent"); code(err) != "draft.live_changed" {
		t.Fatalf("publish over newer live: %s", code(err))
	}
	if rec := f.get("alpha.example.com", "/live.html"); rec.Code != 200 {
		t.Fatalf("live change lost: %d", rec.Code)
	}
	if got, _ := f.p.GetDraft(ctx, d.ID); got.State != DraftOpen {
		t.Fatalf("refused draft state: %s", got.State)
	}
	if err := f.p.DiscardDraft(ctx, s.ID, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.GetDraft(ctx, d.ID); code(err) != "draft.not_found" {
		t.Fatalf("discarded draft: %s", code(err))
	}
}

func TestGCKeepsDraftObjectsAndExpiry(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	d, err := f.p.CreateDraft(ctx, s.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	fi, err := f.p.WriteFileIn(ctx, Target{Site: s.ID, Draft: d.ID}, "/only-in-draft.html", "", []byte("<p>only here</p>"))
	if err != nil {
		t.Fatal(err)
	}
	ix, _ := f.p.store.ReadDraft(s.ID, d.ID, d.BaseGeneration)
	obj := f.p.store.ObjectFile(s.ID, ix.Files[fi.Path].SHA256)
	// Live moves on several times, so the draft's base is no longer among the newest releases.
	for i := range 12 {
		f.now = f.now.Add(time.Minute)
		if _, err := f.p.WriteFile(ctx, s.ID, "/n.html", etagOf(t, f, s.ID, "/n.html"), []byte{byte('a' + i)}); err != nil {
			t.Fatal(err)
		}
	}
	f.now = f.now.Add(time.Hour)
	age(t, filepath.Join(f.dir, "content", "sites", s.ID), f.now.Add(-30*time.Minute))
	if _, err := f.p.GC(ctx, 10*time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(obj); err != nil {
		t.Fatalf("GC removed an object only the draft uses: %v", err)
	}
	if _, err := f.p.DraftChanges(ctx, s.ID, d.ID); err != nil {
		t.Fatalf("draft base collected: %v", err)
	}
	// Untouched for 14 days: expired, its files go with the next collection.
	f.now = f.now.Add(DraftTTL)
	if got, _ := f.p.GetDraft(ctx, d.ID); got.State != DraftExpired {
		t.Fatalf("state after 14 days: %s", got.State)
	}
	if n, err := f.p.ExpireDrafts(ctx); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	age(t, filepath.Join(f.dir, "content", "sites", s.ID), f.now.Add(-time.Hour))
	if _, err := f.p.GC(ctx, 10*time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(obj); !os.IsNotExist(err) {
		t.Fatalf("expired draft's object kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "content", filepath.FromSlash(content.DraftPath(s.ID, d.ID)))); !os.IsNotExist(err) {
		t.Fatalf("expired draft index kept: %v", err)
	}
}

func etagOf(t *testing.T, f *fx, site, path string) string {
	t.Helper()
	_, fi, err := f.p.ReadText(context.Background(), site, path)
	if err != nil {
		return ""
	}
	return fi.ETag
}

// age sets the modification time of everything below dir.
func age(t *testing.T, dir string, at time.Time) {
	t.Helper()
	filepath.Walk(dir, func(p string, _ os.FileInfo, err error) error {
		if err == nil {
			os.Chtimes(p, at, at)
		}
		return nil
	})
}

func TestGCKeepsSessionUploadsUntilTheSessionGoes(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	u, err := f.p.AddUpload(ctx, s.ID, "sess-1", "notes.txt", strings.NewReader("kept for the session"))
	if err != nil {
		t.Fatal(err)
	}
	obj := f.p.store.ObjectFile(s.ID, u.SHA256)
	f.now = f.now.Add(time.Hour)
	age(t, filepath.Join(f.dir, "content", "sites", s.ID), f.now.Add(-30*time.Minute))
	if _, err := f.p.GC(ctx, 10*time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(obj); err != nil {
		t.Fatalf("GC removed an upload the session still has: %v", err)
	}
	if err := f.p.DeleteSessionData(ctx, "sess-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.GC(ctx, 10*time.Minute, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(obj); !os.IsNotExist(err) {
		t.Fatalf("upload of a deleted session kept: %v", err)
	}
}

func TestUpdateDraftFromLive(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	d, err := f.p.CreateDraft(ctx, s.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	dt := Target{Site: s.ID, Draft: d.ID}
	etag := func(tg Target, path string) string {
		_, fi, _ := f.p.ReadTextIn(ctx, tg, path)
		return fi.ETag
	}
	// The draft: changes the home page and the stylesheet, adds a page, removes nothing.
	if _, err := f.p.WriteFileIn(ctx, dt, "/index.html", etag(dt, "/index.html"), []byte("<h1>draft home</h1>")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFileIn(ctx, dt, "/css/site.css", etag(dt, "/css/site.css"), []byte("body{color:red}")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFileIn(ctx, dt, "/new.html", "", []byte("<p>new</p>")); err != nil {
		t.Fatal(err)
	}
	// Live meanwhile: changes the stylesheet too (a conflict), adds its own page.
	if _, err := f.p.WriteFile(ctx, s.ID, "/css/site.css", etag(Live(s.ID), "/css/site.css"), []byte("body{color:blue}")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFile(ctx, s.ID, "/news.html", "", []byte("<p>news</p>")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.PublishDraft(ctx, s.ID, d.ID, "agent"); code(err) != "draft.live_changed" {
		t.Fatalf("publish before update: %s", code(err))
	}
	up, err := f.p.UpdateDraftFromLive(ctx, s.ID, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	cur, _ := f.p.Get(ctx, s.ID)
	if up.Base != cur.Generation || len(up.Conflicts) != 1 || up.Conflicts[0] != "/css/site.css" {
		t.Fatalf("update: %+v (live %d)", up, cur.Generation)
	}
	read := func(path string) string {
		text, _, err := f.p.ReadTextIn(ctx, dt, path)
		if err != nil {
			return "<" + code(err) + ">"
		}
		return text
	}
	for path, want := range map[string]string{
		"/index.html":   "<h1>draft home</h1>", // the draft's change
		"/new.html":     "<p>new</p>",          // the draft's page
		"/news.html":    "<p>news</p>",         // live's page
		"/css/site.css": "body{color:blue}",    // the conflict keeps live's version
	} {
		if got := read(path); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	// Now it publishes, without losing what live had.
	if _, err := f.p.PublishDraft(ctx, s.ID, d.ID, "agent"); err != nil {
		t.Fatal(err)
	}
	if rec := f.get("alpha.example.com", "/news.html"); rec.Code != 200 {
		t.Fatalf("live page lost: %d", rec.Code)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>draft home</h1>" {
		t.Fatalf("draft change not published: %q", rec.Body.String())
	}
}
