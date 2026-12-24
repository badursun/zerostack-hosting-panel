package publish

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/archive"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/content"
	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/origin"
)

type fx struct {
	t    *testing.T
	dir  string
	p    *Publisher
	d    *db.DB
	now  time.Time
	orig *origin.Server
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newFx(t *testing.T) *fx {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(context.Background(), filepath.Join(dir, "control", "zerostack.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ist, _ := time.LoadLocation("Europe/Istanbul")
	p, err := New(d, dir, "panel.example.org", ist, quiet())
	if err != nil {
		t.Fatal(err)
	}
	f := &fx{t: t, dir: dir, p: p, d: d, now: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)}
	p.now = func() time.Time { return f.now }
	o, err := origin.New(&config.Config{DataDir: dir, OriginReload: time.Second}, quiet())
	if err != nil {
		t.Fatal(err)
	}
	f.orig = o
	return f
}

func (f *fx) zip(files map[string]string) string {
	f.t.Helper()
	p := filepath.Join(f.t.TempDir(), "site.zip")
	out, _ := os.Create(p)
	w := zip.NewWriter(out)
	for name, body := range files {
		fw, _ := w.Create(name)
		fw.Write([]byte(body))
	}
	w.Close()
	out.Close()
	return p
}

// get fetches a path from origin after reloading the manifest.
func (f *fx) get(host, path string, headers ...string) *httptest.ResponseRecorder {
	f.orig.Reload(true)
	r := httptest.NewRequest("GET", path, nil)
	r.Host = host
	for i := 0; i+1 < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	f.orig.Handler().ServeHTTP(rec, r)
	return rec
}

func code(err error) string {
	var pe *Error
	var ae *archive.Error
	switch {
	case err == nil:
		return ""
	case errors.As(err, &pe):
		return pe.Code
	case errors.As(err, &ae):
		return ae.Code
	}
	return "other: " + err.Error()
}

var bigCSS = strings.Repeat("body { margin: 0; padding: 0; }\n", 200)

func (f *fx) create(name, domain string) Site {
	f.t.Helper()
	s, rep, err := f.p.Create(context.Background(), CreateInput{Name: name, Domain: domain, ExpiresOn: "2027-12-17",
		ZipPath: f.zip(map[string]string{"index.html": "<h1>" + name + "</h1>", "css/site.css": bigCSS, "old.asp": "<% %>"})})
	if err != nil {
		f.t.Fatalf("create %s: %v", name, err)
	}
	if rep.Files != 2 || rep.SkippedTotal != 1 {
		f.t.Fatalf("report: %+v", rep)
	}
	return s
}

func TestCreateServeAndIsolation(t *testing.T) {
	f := newFx(t)
	a := f.create("Alpha", "Alpha.Example.com")
	b := f.create("Beta", "beta.example.com")
	if a.State != "active" || a.OpensOn != "2026-12-17" || a.PrimaryDomain() != "alpha.example.com" || a.Generation != 1 {
		t.Fatalf("site: %+v", a)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Code != 200 || rec.Body.String() != "<h1>Alpha</h1>" {
		t.Fatalf("alpha: %d %q", rec.Code, rec.Body.String())
	}
	if rec := f.get("beta.example.com", "/"); rec.Body.String() != "<h1>Beta</h1>" {
		t.Fatalf("beta: %q", rec.Body.String())
	}
	if rec := f.get("alpha.example.com", "/old.asp"); rec.Code != 404 {
		t.Fatalf("skipped .asp served: %d", rec.Code)
	}
	if rec := f.get("alpha.example.com", "/css/site.css", "Accept-Encoding", "br"); rec.Header().Get("Content-Encoding") != "br" {
		t.Fatal("css not precompressed")
	}
	// Same content in two sites is still stored per site.
	if _, err := os.Stat(filepath.Join(f.dir, "content", "sites", b.ID, "objects")); err != nil {
		t.Fatal(err)
	}
}

func TestCreateValidation(t *testing.T) {
	f := newFx(t)
	f.create("Alpha", "alpha.example.com")
	good := f.zip(map[string]string{"index.html": "x"})
	cases := []struct {
		in   CreateInput
		want string
	}{
		{CreateInput{Name: "X", Domain: "alpha.example.com", ExpiresOn: "2027-01-01", ZipPath: good}, "domain.taken"},
		{CreateInput{Name: "X", Domain: "https://new.example.com/x", ExpiresOn: "2027-01-01", ZipPath: good}, "domain.not_bare"},
		{CreateInput{Name: "X", Domain: "panel.example.org", ExpiresOn: "2027-01-01", ZipPath: good}, "domain.reserved"},
		{CreateInput{Name: " ", Domain: "n.example.com", ExpiresOn: "2027-01-01", ZipPath: good}, "site.invalid_name"},
		{CreateInput{Name: "X", Domain: "n.example.com", ExpiresOn: "2027-02-30", ZipPath: good}, "site.invalid_date"},
		{CreateInput{Name: "X", Domain: "n.example.com", OpensOn: "2027-05-01", ExpiresOn: "2027-01-01", ZipPath: good}, "site.expiry_before_opening"},
		{CreateInput{Name: "X", Domain: "n.example.com", ExpiresOn: "2027-01-01", ZipPath: f.zip(map[string]string{"home.html": "x"})}, "archive.no_index"},
		{CreateInput{Name: "X", Domain: "n.example.com", ExpiresOn: "2027-01-01", ZipPath: f.zip(map[string]string{"index.html": "x", "../e.html": "x"})}, "archive.traversal"},
	}
	for _, c := range cases {
		if _, _, err := f.p.Create(context.Background(), c.in); code(err) != c.want {
			t.Errorf("%+v: %s, want %s", c.in, code(err), c.want)
		}
	}
	list, _ := f.p.List(context.Background())
	if len(list) != 1 {
		t.Fatalf("failed creations left sites behind: %d", len(list))
	}
	m, _ := manifest.Read(filepath.Join(f.dir, "content", manifest.FileName))
	if len(m.Hosts) != 1 {
		t.Fatalf("manifest hosts: %v", m.Hosts)
	}
	// The domain of a failed creation stays free.
	if _, _, err := f.p.Create(context.Background(), CreateInput{Name: "N", Domain: "n.example.com", ExpiresOn: "2027-01-01", ZipPath: good}); err != nil {
		t.Fatal(err)
	}
}

func TestEditConflictsRenameDelete(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	text, fi, err := f.p.ReadText(ctx, s.ID, "/index.html")
	if err != nil || text != "<h1>Alpha</h1>" {
		t.Fatal(text, err)
	}
	before := f.get("alpha.example.com", "/").Header().Get("ETag")
	fi2, err := f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte("<h1>Edited</h1>"))
	if err != nil {
		t.Fatal(err)
	}
	rec := f.get("alpha.example.com", "/", "If-None-Match", before)
	if rec.Code != 200 || rec.Body.String() != "<h1>Edited</h1>" || rec.Header().Get("ETag") == before {
		t.Fatalf("edit not served: %d %q", rec.Code, rec.Body.String())
	}
	if rec := f.get("alpha.example.com", "/", "If-None-Match", fi2.ETag); rec.Code != 304 {
		t.Fatalf("new etag: %d", rec.Code)
	}
	// A stale editor (old ETag) is refused.
	if _, err := f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte("stale")); code(err) != "files.conflict" {
		t.Fatalf("stale write: %v", err)
	}
	if _, err := f.p.WriteFile(ctx, s.ID, "/new.html", "", []byte("new")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFile(ctx, s.ID, "/new.html", "", []byte("again")); code(err) != "files.exists" {
		t.Fatalf("create over existing: %v", err)
	}
	for p, want := range map[string]string{"/x.php": "files.blocked_type", "/.env": "files.blocked_type", "/../x.html": "files.invalid_path", "/a/": "files.invalid_path"} {
		if _, err := f.p.WriteFile(ctx, s.ID, p, "", []byte("x")); code(err) != want {
			t.Errorf("write %s: %v, want %s", p, err, want)
		}
	}
	if err := f.p.Rename(ctx, s.ID, "/new.html", "/new.php"); code(err) != "files.blocked_type" {
		t.Fatalf("rename to .php: %v", err)
	}
	if err := f.p.Rename(ctx, s.ID, "/css", "/styles"); err != nil {
		t.Fatal(err)
	}
	if f.get("alpha.example.com", "/css/site.css").Code != 404 || f.get("alpha.example.com", "/styles/site.css").Code != 200 {
		t.Fatal("folder rename not served")
	}
	if err := f.p.Remove(ctx, s.ID, "/index.html"); code(err) != "files.index_required" {
		t.Fatalf("delete index: %v", err)
	}
	if err := f.p.Remove(ctx, s.ID, "/styles"); err != nil {
		t.Fatal(err)
	}
	if f.get("alpha.example.com", "/styles/site.css").Code != 404 {
		t.Fatal("deleted file still served")
	}
	if err := f.p.MakeDir(ctx, s.ID, "/img"); err != nil {
		t.Fatal(err)
	}
	up, err := f.p.UploadFiles(ctx, s.ID, "/img", []Upload{{Name: "a.svg", R: strings.NewReader("<svg/>")}})
	if err != nil || len(up) != 1 || up[0].Path != "/img/a.svg" {
		t.Fatal(up, err)
	}
	l, _ := f.p.ListFiles(ctx, s.ID)
	if len(l.Dirs) != 0 {
		t.Fatalf("dir marker must disappear once the folder has files: %v", l.Dirs)
	}
}

func TestConcurrentEditsOneWins(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	_, fi, _ := f.p.ReadText(ctx, s.ID, "/index.html")
	var wg sync.WaitGroup
	results := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, results[i] = f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte(strings.Repeat("v", i+1)))
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range results {
		switch code(err) {
		case "":
			ok++
		case "files.conflict":
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d concurrent writes with the same base succeeded", ok)
	}
}

func TestRedirectsStateDatesDelete(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	err := f.p.SetRedirects(ctx, s.ID, []content.Redirect{{From: "/hakkimizda.asp", To: "/about.html"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.get("alpha.example.com", "/hakkimizda.asp"); rec.Code != 301 || rec.Header().Get("Location") != "/about.html" {
		t.Fatalf("redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	for name, rules := range map[string][]content.Redirect{
		"redirect.loop":              {{From: "/a", To: "/b"}, {From: "/b", To: "/a"}},
		"redirect.external_disabled": {{From: "/a", To: "https://example.org/"}},
		"redirect.invalid":           {{From: "/a", To: "/b\r\nX: y"}},
		"redirect.duplicate":         {{From: "/a", To: "/b"}, {From: "/a", To: "/c"}},
	} {
		if err := f.p.SetRedirects(ctx, s.ID, rules, false); code(err) != name {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The same query in another order is the same old address.
	if err := f.p.SetRedirects(ctx, s.ID, []content.Redirect{{From: "/p.asp?a=1&b=2", To: "/x"}, {From: "/p.asp?b=2&a=1", To: "/y"}}, false); code(err) != "redirect.duplicate" {
		t.Errorf("reordered query: %v", err)
	}
	if got, _ := f.p.Redirects(ctx, s.ID); len(got) != 1 {
		t.Fatalf("refused rules replaced the stored ones: %v", got)
	}

	// Dates: extend by one year (leap-day clamp).
	leap := "2028-02-29"
	if _, err := f.p.UpdateDetails(ctx, s.ID, DetailsInput{ExpiresOn: &leap}); err != nil {
		t.Fatal(err)
	}
	ext, _ := f.p.ExtendOneYear(ctx, s.ID, true)
	if ext.To != "2029-02-28" {
		t.Fatalf("dry run: %+v", ext)
	}
	if cur, _ := f.p.Get(ctx, s.ID); cur.ExpiresOn != leap {
		t.Fatal("dry run changed the date")
	}
	f.p.ExtendOneYear(ctx, s.ID, false)
	if cur, _ := f.p.Get(ctx, s.ID); cur.ExpiresOn != "2029-02-28" {
		t.Fatalf("extend: %s", cur.ExpiresOn)
	}
	// Expired sites keep serving.
	past := "2026-01-01"
	opens := "2025-01-01"
	f.p.UpdateDetails(ctx, s.ID, DetailsInput{OpensOn: &opens, ExpiresOn: &past})
	if cur, _ := f.p.Get(ctx, s.ID); cur.Renewal != "expired" || f.get("alpha.example.com", "/").Code != 200 {
		t.Fatal("expired site must stay online")
	}

	// Domains: www alias redirecting to the primary.
	doms := []DomainInput{{Name: "alpha.example.com", Primary: true}, {Name: "www.alpha.example.com", Redirect: true}}
	if _, err := f.p.UpdateDetails(ctx, s.ID, DetailsInput{Domains: &doms}); err != nil {
		t.Fatal(err)
	}
	if rec := f.get("www.alpha.example.com", "/x"); rec.Code != 301 || rec.Header().Get("Location") != "https://alpha.example.com/x" {
		t.Fatalf("www alias: %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// Suspend / resume / delete.
	if err := f.p.Delete(ctx, s.ID, "Alpha"); code(err) != "site.delete_active" {
		t.Fatalf("delete active: %v", err)
	}
	f.p.SetState(ctx, s.ID, "suspended")
	if f.get("alpha.example.com", "/").Code != 503 {
		t.Fatal("suspended site not 503")
	}
	f.p.SetState(ctx, s.ID, "active")
	if f.get("alpha.example.com", "/").Code != 200 {
		t.Fatal("resumed site not served")
	}
	f.p.SetState(ctx, s.ID, "suspended")
	if err := f.p.Delete(ctx, s.ID, "wrong"); code(err) != "site.delete_confirmation" {
		t.Fatalf("wrong confirmation: %v", err)
	}
	if err := f.p.Delete(ctx, s.ID, "ALPHA.example.com"); err != nil {
		t.Fatal(err)
	}
	if f.get("alpha.example.com", "/").Code != 404 {
		t.Fatal("deleted site still routed")
	}
	// Its domain is free again.
	f.create("Alpha 2", "alpha.example.com")
	// GC removes the deleted site's content after the grace period.
	f.now = f.now.Add(time.Hour)
	st, err := f.p.GC(ctx, 10*time.Minute, nil)
	if err != nil || st.Sites != 1 {
		t.Fatalf("gc: %+v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "content", "sites", s.ID)); !os.IsNotExist(err) {
		t.Fatal("deleted site content remains")
	}
}

func TestGCKeepsCurrentAndRecentGenerations(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	_, fi, _ := f.p.ReadText(ctx, s.ID, "/index.html")
	f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte("<h1>v2</h1>"))
	// Within the grace period nothing is collected.
	st, _ := f.p.GC(ctx, 10*time.Minute, nil)
	if st.Indexes != 0 || st.Objects != 0 {
		t.Fatalf("collected inside grace: %+v", st)
	}
	// Age every file, then collect.
	old := time.Now().Add(-time.Hour)
	filepath.Walk(filepath.Join(f.dir, "content", "sites", s.ID), func(p string, _ os.FileInfo, _ error) error {
		os.Chtimes(p, old, old)
		return nil
	})
	f.now = time.Now()
	st, err := f.p.GC(ctx, 10*time.Minute, nil)
	// Both generations are within the release catalog (ADR-0009): nothing is collected.
	// Collection beyond the catalog is covered by TestOnlyTheNewestReleasesAreKept.
	if err != nil || st.Indexes != 0 || st.Objects != 0 {
		t.Fatalf("gc: %+v %v", st, err)
	}
	if rec := f.get("alpha.example.com", "/"); rec.Body.String() != "<h1>v2</h1>" {
		t.Fatal("current content lost")
	}
	if rec := f.get("alpha.example.com", "/css/site.css", "Accept-Encoding", "gzip"); rec.Code != 200 || rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("shared objects/derivatives of the current generation were collected")
	}
}

func TestReplaceAndRecovery(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s := f.create("Alpha", "alpha.example.com")
	// A broken archive leaves the site untouched.
	if _, err := f.p.ReplaceContent(ctx, s.ID, f.zip(map[string]string{"nope.html": "x"}), "site.zip"); code(err) != "archive.no_index" {
		t.Fatal(err)
	}
	if f.get("alpha.example.com", "/").Body.String() != "<h1>Alpha</h1>" {
		t.Fatal("failed replace changed the site")
	}
	rep, err := f.p.ReplaceContent(ctx, s.ID, f.zip(map[string]string{"site/index.html": "<h1>New</h1>"}), "site.zip")
	if err != nil || rep.Root != "site" {
		t.Fatal(rep, err)
	}
	if f.get("alpha.example.com", "/").Body.String() != "<h1>New</h1>" || f.get("alpha.example.com", "/css/site.css").Code != 404 {
		t.Fatal("replace is not a full replacement")
	}
	// Crash between staging and commit: recovery discards it and rebuilds the manifest.
	f.d.W.Exec(`INSERT INTO publications (site_id, generation, reason, state, created_at) VALUES (?, 99, 'x', 'staging', 0)`, s.ID)
	os.Remove(filepath.Join(f.dir, "content", manifest.FileName))
	if err := f.p.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	var state string
	f.d.R.QueryRow(`SELECT state FROM publications WHERE generation = 99`).Scan(&state)
	if state != "failed" || f.get("alpha.example.com", "/").Body.String() != "<h1>New</h1>" {
		t.Fatalf("recovery: state=%s", state)
	}
}

func TestFingerprintIgnoresMetadata(t *testing.T) {
	a := map[string]*content.Entry{"/a": {SHA256: strings.Repeat("a", 64), MTime: time.Unix(1, 0)}}
	b := map[string]*content.Entry{"/a": {SHA256: strings.Repeat("a", 64), MTime: time.Unix(2, 0), Enc: map[string]int64{"br": 1}}}
	c := map[string]*content.Entry{"/b": {SHA256: strings.Repeat("a", 64)}}
	if Fingerprint(a) != Fingerprint(b) || Fingerprint(a) == Fingerprint(c) {
		t.Fatal("fingerprint")
	}
}

func TestPruneHistoryKeepsWhatARollbackNeeds(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	// The busy site failed for a long time; its last good releases are old but still needed.
	add := func(site string, gen int, state string) {
		if _, err := f.d.W.Exec(`INSERT INTO publications (site_id, generation, reason, state, created_at) VALUES (?, ?, 'x', ?, 1)`, site, gen, state); err != nil {
			t.Fatal(err)
		}
	}
	for g := 1; g <= 150; g++ {
		add("s_ok", g, "committed")
		if g <= 30 {
			add("s_bad", g, "committed")
		} else {
			add("s_bad", g, "failed")
		}
	}
	if err := f.p.PruneHistory(ctx); err != nil {
		t.Fatal(err)
	}
	count := func(site, state string) (n int) {
		if err := f.d.R.QueryRow(`SELECT count(*) FROM publications WHERE site_id = ? AND state = ?`, site, state).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("s_ok", "committed"); n != keepHistory {
		t.Errorf("s_ok keeps %d", n)
	}
	if n := count("s_bad", "committed"); n != RetainReleases {
		t.Errorf("s_bad keeps %d releases", n)
	}
}

// Server-side and sensitive file names are never published, however they enter the site:
// ZIP ingestion, upload, rename or a new file in the editor.
func TestBlockedFileTypesNeverPublished(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	blocked := map[string]string{
		"/x.asp":       "server_side",
		"/x.php":       "server_side",
		"/.env":        "sensitive",
		"/.git/config": "sensitive",
		"/.htaccess":   "sensitive",
		"/web.config":  "sensitive",
	}
	zipFiles := map[string]string{"index.html": "<h1>blocked</h1>", "a.txt": "keep"}
	for p := range blocked {
		zipFiles[strings.TrimPrefix(p, "/")] = "SECRET"
	}
	site, _, err := f.p.Create(ctx, CreateInput{Name: "Blocked", Domain: "blocked.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(zipFiles)})
	if err != nil {
		t.Fatal(err)
	}
	f.orig.Reload(true)
	for p := range blocked {
		// ZIP: skipped on ingestion, never served.
		if rec := f.get("blocked.example.com", p); rec.Code != 404 {
			t.Errorf("zip %s served: %d", p, rec.Code)
		}
		// Editor create.
		if _, err := f.p.WriteFile(ctx, site.ID, p, "", []byte("SECRET")); code(err) != "files.blocked_type" {
			t.Errorf("write %s: %v", p, err)
		}
		// Rename an existing file onto the blocked name.
		if err := f.p.Rename(ctx, site.ID, "/a.txt", p); code(err) != "files.blocked_type" {
			t.Errorf("rename to %s: %v", p, err)
		}
	}
	// Upload with a blocked base name (uploads cannot contain a slash).
	for _, name := range []string{"x.asp", "x.php", ".env", ".htaccess", "web.config"} {
		if _, err := f.p.UploadFiles(ctx, site.ID, "/", []Upload{{Name: name, R: strings.NewReader("SECRET")}}); code(err) != "files.blocked_type" {
			t.Errorf("upload %s: %v", name, err)
		}
	}
	// A blocked directory name is refused too.
	for _, dir := range []string{"/.git", "/bin", "/App_Data"} {
		if err := f.p.MakeDir(ctx, site.ID, dir); code(err) != "files.blocked_type" {
			t.Errorf("mkdir %s: %v", dir, err)
		}
	}
	// Nothing was published under a blocked name and the site still serves its index.
	l, err := f.p.ListFiles(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, fi := range l.Files {
		if _, bad := blocked[fi.Path]; bad {
			t.Errorf("blocked file listed: %s", fi.Path)
		}
	}
	f.orig.Reload(true)
	for p := range blocked {
		if rec := f.get("blocked.example.com", p); rec.Code != 404 || strings.Contains(rec.Body.String(), "SECRET") {
			t.Errorf("%s became reachable: %d %q", p, rec.Code, rec.Body.String())
		}
	}
	if rec := f.get("blocked.example.com", "/a.txt"); rec.Code != 200 || rec.Body.String() != "keep" {
		t.Fatalf("a.txt was changed by the refused renames: %d %q", rec.Code, rec.Body.String())
	}
}

func TestArchiveInvalidNameLeavesNoSiteOrChange(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	bad := f.zip(map[string]string{"index.html": "<h1>new</h1>", "photos/a?b.html": "x"})
	for _, name := range []string{"photos/a?b.html", "photos/a#b.html"} {
		bad = f.zip(map[string]string{"index.html": "<h1>new</h1>", name: "x"})
		_, _, err := f.p.Create(ctx, CreateInput{Name: "Bad", Domain: "bad.example.com", ExpiresOn: "2030-01-01", ZipPath: bad})
		var ae *archive.Error
		if !errors.As(err, &ae) || ae.Code != "archive.invalid_name" || ae.Entry != name {
			t.Fatalf("create with %q: %v", name, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(f.dir, "content", "sites"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("rejected archive left a site folder: %v", entries)
	}
	if list, _ := f.p.List(ctx); len(list) != 0 {
		t.Fatalf("rejected archive left sites: %+v", list)
	}
	// Replacing an existing site is refused before anything is published.
	s := f.create("Good", "good.example.com")
	if _, err := f.p.ReplaceContent(ctx, s.ID, bad, "bad.zip"); code(err) != "archive.invalid_name" {
		t.Fatalf("replace with invalid name: %v", err)
	}
	f.orig.Reload(true)
	if rec := f.get("good.example.com", "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "Good") {
		t.Fatalf("existing site changed: %d %q", rec.Code, rec.Body.String())
	}
}

func TestCreateWithRedirects(t *testing.T) {
	f := newFx(t)
	good := f.zip(map[string]string{"index.html": "x", "news-7.html": "seven"})
	// A bad rule refuses the whole site before anything is published.
	bad := []content.Redirect{{From: "/a.asp", To: "/"}, {From: "/a.asp", To: "/news-7.html"}}
	if _, _, err := f.p.Create(context.Background(), CreateInput{Name: "X", Domain: "x.example.com", ExpiresOn: "2027-01-01", ZipPath: good, Redirects: bad}); code(err) != "redirect.duplicate" {
		t.Fatalf("duplicate rule: %s", code(err))
	}
	ext := []content.Redirect{{From: "/out", To: "https://example.org/"}}
	if _, _, err := f.p.Create(context.Background(), CreateInput{Name: "X", Domain: "x.example.com", ExpiresOn: "2027-01-01", ZipPath: good, Redirects: ext}); code(err) != "redirect.external_disabled" {
		t.Fatalf("external rule: %s", code(err))
	}
	if list, _ := f.p.List(context.Background()); len(list) != 0 {
		t.Fatalf("refused creations left sites behind: %d", len(list))
	}
	rules := []content.Redirect{{From: "/haber.asp?id=7", To: "/news-7.html"}, {From: "/default.asp", To: "/", Code: 308}}
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: "X", Domain: "x.example.com", ExpiresOn: "2027-01-01", ZipPath: good, Redirects: rules})
	if err != nil {
		t.Fatal(err)
	}
	if s.Generation != 1 {
		t.Fatalf("redirects took a generation of their own: %d", s.Generation)
	}
	if rules[0].Code != 0 {
		t.Fatal("the caller's rules were changed")
	}
	got, err := f.p.Redirects(context.Background(), s.ID)
	if err != nil || len(got) != 2 || got[0].Code != 301 || got[1].Code != 308 {
		t.Fatalf("redirects: %+v %v", got, err)
	}
	if rec := f.get("x.example.com", "/haber.asp?id=7"); rec.Code != 301 || rec.Header().Get("Location") != "/news-7.html" {
		t.Fatalf("query redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
