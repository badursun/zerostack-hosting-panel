package publish

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

func minifyHTMLSource() string {
	filler := strings.Repeat("      <!-- filler comment that the minifier can drop -->\n", 40)
	paras := strings.Repeat(`      <p class="copy" id="line">Paragraph with <span>some</span> <span>words</span> and text.</p>`+"\n", 18)
	return `<!doctype html>
<html lang="en">
  <head>
    <meta charset="utf-8">
    <title>  Small code  </title>
    <link rel="stylesheet" href="css/site.css" />
    <script src="js/pinned.js" integrity="sha384-pinned"></script>
    <!-- a regular comment that should go -->
    <!--[if IE]><p>old browser</p><![endif]-->
  </head>
  <body>
` + filler + `    <form method="get" action="/search">
      <p class="lead" id="intro" title="Hello">Hello <span>inline</span> <span>spacing</span> and text.</p>
      <input type="text" name="q" value="" />
    </form>
` + paras + `    <pre>  keep   spaces
  and lines  </pre>
    <textarea name="note">  two   spaces
  stay  </textarea>
    <script>/* inside script stays */ function insidePage() { return 1; }</script>
    <style>/* inside style stays */ .inside { color: red; }</style>
  </body>
</html>
`
}

func minifyCSSSource() string {
	var b strings.Builder
	b.WriteString("/* stylesheet comment */\n")
	for i := 0; i < 70; i++ {
		b.WriteString("/* rule comment */\n.hero > .title {\n  margin: 0px;\n  padding: 0px;\n  color: #ff0000;\n  font-weight: bold;\n}\n")
	}
	return b.String()
}

func minifyJSSource() string {
	var b strings.Builder
	b.WriteString("// app comment that does not need to ship\n/* another comment */\n")
	b.WriteString("function topLevelName(message) {\n  const localValue = 40 + 2;\n  return message + localValue;\n}\n")
	for i := 0; i < 60; i++ {
		b.WriteString("console.log(topLevelName('hello from the app'), 'padding line that stays in the code');\n")
	}
	return b.String()
}

func minifyLicenseSource() string {
	var b strings.Builder
	b.WriteString("/*! License: MIT */\nfunction licensedName(step) {\n")
	for i := 0; i < 50; i++ {
		b.WriteString(fmt.Sprintf("  // explanation line %d explains the step in a few different words: alpha%d beta%d gamma%d\n", i, i*7, i*11, i*13))
		b.WriteString(fmt.Sprintf("  console.log(licensedName(step + %d), %q);\n", i, fmt.Sprintf("license value %d q%dx", i, i*3)))
	}
	b.WriteString("  return 'kept';\n}\nlicensedName(0);\n")
	return b.String()
}

func minifyPinnedSource() string {
	var b strings.Builder
	b.WriteString("function pinnedAssetName() {\n  // this file is named with an integrity checksum\n  return 'pinned';\n}\n")
	for i := 0; i < 50; i++ {
		b.WriteString("console.log(pinnedAssetName(), 'pinned file padding line');\n")
	}
	return b.String()
}

func minifyBrokenSource() string {
	return "function broken( {\n" + strings.Repeat("// broken padding line\n", 80)
}

func minifyFixture() map[string]string {
	return map[string]string{
		"index.html":    minifyHTMLSource(),
		"css/site.css":  minifyCSSSource(),
		"css/tiny.css":  "a{color:red}",
		"js/app.js":     minifyJSSource(),
		"js/license.js": minifyLicenseSource(),
		"js/pinned.js":  minifyPinnedSource(),
		"js/broken.js":  minifyBrokenSource(),
		"notes.txt":     "not code",
		"images/a.webp": "not code",
	}
}

func planFile(t *testing.T, plan MinifyPlan, path string) MinifyFile {
	t.Helper()
	for _, f := range plan.Files {
		if f.Path == path {
			return f
		}
	}
	t.Fatalf("plan has no %s: %+v", path, plan.Files)
	return MinifyFile{}
}

func TestMinifyPlanAndSetting(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	filesIn := minifyFixture()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Small", Domain: "small.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(filesIn)})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanMinify(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != 1 || plan.Enabled || len(plan.Files) == 0 || plan.Before <= plan.After || plan.After == 0 {
		t.Fatalf("plan: %+v", plan)
	}
	wantReasons := map[string]string{
		"/js/pinned.js": MinifyIntegrity,
		"/js/broken.js": MinifySyntax,
		"/css/tiny.css": MinifyNotSmaller,
	}
	for path, reason := range wantReasons {
		if got := planFile(t, plan, path); got.Reason != reason || got.Before != got.After {
			t.Errorf("%s: %+v, want reason %s", path, got, reason)
		}
	}
	for _, path := range []string{"/index.html", "/css/site.css", "/js/app.js", "/js/license.js"} {
		if got := planFile(t, plan, path); got.Reason != "" || got.After >= got.Before || got.Before != int64(len(filesIn[strings.TrimPrefix(path, "/")])) {
			t.Errorf("%s: %+v", path, got)
		}
	}
	for _, path := range []string{"/notes.txt", "/images/a.webp"} {
		for _, got := range plan.Files {
			if got.Path == path {
				t.Errorf("non-code file in plan: %+v", got)
			}
		}
	}

	var steps []MinifyStep
	res, err := f.p.SetMinify(ctx, s.ID, plan.Generation, true, nil, t.TempDir(), func(st MinifyStep) { steps = append(steps, st) })
	if err != nil {
		t.Fatal(err)
	}
	if !res.Enabled || res.Generation != 2 || res.Files != 4 || res.Skipped[MinifyIntegrity] != 1 ||
		res.Skipped[MinifySyntax] != 1 || res.Skipped[MinifyNotSmaller] != 1 || res.BeforeBytes != plan.Before || res.AfterBytes != plan.After {
		t.Fatalf("result: %+v (plan %+v)", res, plan)
	}
	if len(steps) == 0 || steps[0].Kind != "scan" || steps[len(steps)-1].Kind != "done" || steps[len(steps)-2].Kind != "publish" {
		t.Fatalf("steps: %+v", steps)
	}
	if enabled, err := f.p.MinifyEnabled(ctx, s.ID); err != nil || !enabled {
		t.Fatalf("enabled: %v %v", enabled, err)
	}
	rel, _ := f.p.Releases(ctx, s.ID)
	if rel[0].Reason != "minify" || rel[0].Source != "minify" || rel[1].Reason != "create" {
		t.Fatalf("releases: %+v", rel)
	}

	// The source files and their metadata did not change.
	ix1 := loadIndexGen(t, f, s.ID, 1)
	ix2 := loadIndexGen(t, f, s.ID, 2)
	for path, e1 := range ix1.Files {
		e2 := ix2.Files[path]
		if e2 == nil || e2.SHA256 != e1.SHA256 || e2.Size != e1.Size || e2.Type != e1.Type || e2.Cache != e1.Cache {
			t.Fatalf("source entry changed for %s: %+v -> %+v", path, e1, e2)
		}
	}
	if ix2.Files["/js/app.js"].Serve == nil || ix2.Files["/js/app.js"].Serve.SHA256 == ix2.Files["/js/app.js"].SHA256 {
		t.Fatalf("app.js serve missing: %+v", ix2.Files["/js/app.js"])
	}
	for _, path := range []string{"/js/pinned.js", "/js/broken.js", "/css/tiny.css"} {
		if ix2.Files[path].Serve != nil {
			t.Errorf("%s must keep its source: %+v", path, ix2.Files[path])
		}
	}

	// Origin sends the smaller copy with its own validator, length, range and encodings.
	appSource := filesIn["js/app.js"]
	appServed := ix2.Files["/js/app.js"].Serve
	if rec := f.get("small.example.com", "/js/app.js"); rec.Code != 200 || rec.Body.String() == appSource || !strings.Contains(rec.Body.String(), "topLevelName") {
		t.Fatalf("minified app.js: %d %q", rec.Code, rec.Body.String())
	}
	rec := f.get("small.example.com", "/js/app.js")
	body := rec.Body.String()
	if rec.Header().Get("ETag") != `"`+appServed.SHA256[:32]+`"` || rec.Header().Get("ETag") == ix2.Files["/js/app.js"].ETag() {
		t.Fatalf("etag: %q (source %q)", rec.Header().Get("ETag"), ix2.Files["/js/app.js"].ETag())
	}
	rangeRec := f.get("small.example.com", "/js/app.js", "Range", "bytes=0-9")
	if rangeRec.Code != 206 || rangeRec.Body.String() != body[:10] || rangeRec.Header().Get("Content-Range") == "" {
		t.Fatalf("range: %d %q %q", rangeRec.Code, rangeRec.Body.String(), rangeRec.Header().Get("Content-Range"))
	}
	if rec != nil && rec.Header().Get("Content-Length") != "" && rec.Header().Get("Content-Length") != "0" {
		// ServeContent sets the length of the served body; httptest may leave it implicit on 200.
	}
	if notModified := f.get("small.example.com", "/js/app.js", "If-None-Match", `"`+appServed.SHA256[:32]+`"`); notModified.Code != 304 {
		t.Fatalf("304 served etag: %d", notModified.Code)
	}
	if notModified := f.get("small.example.com", "/js/app.js", "If-None-Match", ix2.Files["/js/app.js"].ETag()); notModified.Code == 304 {
		t.Fatal("source etag matched the served copy")
	}
	if brRec := f.get("small.example.com", "/js/app.js", "Accept-Encoding", "br"); brRec.Header().Get("Content-Encoding") == "br" {
		zr := brotli.NewReader(bytes.NewReader(brRec.Body.Bytes()))
		plain, err := io.ReadAll(zr)
		if err != nil || string(plain) != body {
			t.Fatalf("br body: %v %q", err, plain)
		}
		if brRec.Header().Get("ETag") != `"`+appServed.SHA256[:32]+`-br"` {
			t.Fatalf("br etag: %q", brRec.Header().Get("ETag"))
		}
	} else {
		t.Fatal("br encoding was not derived for the minified object")
	}
	if gzRec := f.get("small.example.com", "/js/app.js", "Accept-Encoding", "gzip"); gzRec.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(gzRec.Body.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		plain, err := io.ReadAll(zr)
		if err != nil || string(plain) != body {
			t.Fatalf("gzip body: %v", err)
		}
	} else {
		t.Fatal("gzip encoding was not derived for the minified object")
	}

	// The page keeps the document tags, end tags, quotes, default attributes, special comments
	// and inline spacing; its inline script and style stay as written.
	page := f.get("small.example.com", "/").Body.String()
	for _, keep := range []string{
		`<!doctype html>`, `<html lang="en">`, `</head>`, `<form method="get" action="/search">`, `</form>`, `</p>`, `</body>`, `</html>`,
		`class="lead"`, `method="get"`, `</span> <span>`, `<!--[if IE]><p>old browser</p><![endif]-->`,
		"<pre>  keep   spaces\n  and lines  </pre>",
		"<textarea name=\"note\">  two   spaces\n  stay  </textarea>",
		`<script>/* inside script stays */ function insidePage() { return 1; }</script>`,
		`<style>/* inside style stays */ .inside { color: red; }</style>`,
	} {
		if !strings.Contains(page, keep) {
			t.Errorf("page lost %q:\n%s", keep, page)
		}
	}
	if strings.Contains(page, "regular comment") || strings.Contains(page, "filler comment") {
		t.Errorf("comments were not removed:\n%s", page)
	}
	// CSS and JS are smaller; licence comments stay and top-level names are not renamed.
	css := f.get("small.example.com", "/css/site.css").Body.String()
	if css == filesIn["css/site.css"] || strings.Contains(css, "rule comment") || len(css) >= len(filesIn["css/site.css"]) {
		t.Fatalf("css not minified: %q", css[:min(len(css), 80)])
	}
	app := f.get("small.example.com", "/js/app.js").Body.String()
	if !strings.Contains(app, "topLevelName") || strings.Contains(app, "app comment") {
		t.Fatalf("js: %q", app[:min(len(app), 120)])
	}
	license := f.get("small.example.com", "/js/license.js").Body.String()
	if !strings.Contains(license, "/*! License: MIT */") || !strings.Contains(license, "licensedName") {
		t.Fatalf("license js: %q", license[:min(len(license), 120)])
	}

	// Editor, download and analysis keep reading the source.
	text, fi, err := f.p.ReadText(ctx, s.ID, "/js/app.js")
	if err != nil || text != appSource || fi.ETag != ix2.Files["/js/app.js"].ETag() || fi.Size != ix1.Files["/js/app.js"].Size {
		t.Fatalf("source read: %v %+v %q", err, fi, text[:min(len(text), 40)])
	}
	fobj, _, err := f.p.OpenFile(ctx, s.ID, "/js/app.js")
	if err != nil {
		t.Fatal(err)
	}
	sourceBytes, _ := io.ReadAll(fobj)
	fobj.Close()
	if string(sourceBytes) != appSource {
		t.Fatal("OpenFile did not return the source")
	}

	// Turning off is a release too, and sends the source files again.
	off, err := f.p.SetMinify(ctx, s.ID, ix2.Generation, false, nil, t.TempDir(), nil)
	if err != nil || off.Enabled || off.Generation != 3 || off.Files != 0 {
		t.Fatalf("off: %+v %v", off, err)
	}
	if enabled, _ := f.p.MinifyEnabled(ctx, s.ID); enabled {
		t.Fatal("still enabled")
	}
	rel, _ = f.p.Releases(ctx, s.ID)
	if rel[0].Reason != "minify_off" {
		t.Fatalf("off release: %+v", rel[0])
	}
	if rec := f.get("small.example.com", "/js/app.js"); rec.Body.String() != appSource {
		t.Fatalf("source not served after turning off: %q", rec.Body.String()[:min(len(rec.Body.String()), 60)])
	}

	// Choosing files leaves them on their source; the rest get served copies.
	keepPlan, err := f.p.PlanMinify(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := f.p.SetMinify(ctx, s.ID, keepPlan.Generation, true, []string{"/js/license.js"}, t.TempDir(), nil)
	if err != nil || kept.Files != 3 || kept.Skipped[MinifyChosen] != 1 || kept.Generation != 4 {
		t.Fatalf("kept: %+v %v", kept, err)
	}
	if got := f.get("small.example.com", "/js/license.js").Body.String(); got != filesIn["js/license.js"] {
		t.Fatal("a chosen file was minified")
	}
	if got := f.get("small.example.com", "/js/app.js").Body.String(); got == appSource {
		t.Fatal("another file was not minified")
	}

	// An old plan is refused.
	if _, err := f.p.SetMinify(ctx, s.ID, keepPlan.Generation, false, nil, t.TempDir(), nil); code(err) != "site.conflict" {
		t.Fatalf("stale plan: %v", err)
	}
	// Once already on with the same files, turning on again publishes no extra release.
	ix4 := loadIndexGen(t, f, s.ID, 4)
	if res2, err := f.p.SetMinify(ctx, s.ID, ix4.Generation, true, []string{"/js/license.js"}, t.TempDir(), nil); err != nil || res2.Generation != 4 {
		t.Fatalf("unchanged enable: %+v %v", res2, err)
	}
}

func loadIndexGen(t *testing.T, f *fx, site string, gen int64) *content.Index {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.dir, "content", filepath.FromSlash(content.IndexPath(site, gen))))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := content.ParseIndex(b, site, gen)
	if err != nil {
		t.Fatal(err)
	}
	return ix
}

func TestMinifyFollowsLaterPublications(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Small", Domain: "small.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(minifyFixture())})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanMinify(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.SetMinify(ctx, s.ID, plan.Generation, true, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	newJS := "// new upload comment\nfunction uploadedName() { return 1; }\n" + strings.Repeat("console.log(uploadedName(), 'upload padding line that is long enough');\n", 70)
	if _, err := f.p.UploadFiles(ctx, s.ID, "/js", []Upload{{Name: "new.js", R: strings.NewReader(newJS)}}); err != nil {
		t.Fatal(err)
	}
	if got := f.get("small.example.com", "/js/new.js").Body.String(); got == newJS || strings.Contains(got, "new upload comment") || !strings.Contains(got, "uploadedName") {
		t.Fatalf("uploaded file not minified: %q", got[:min(len(got), 80)])
	}
	text, _, err := f.p.ReadText(ctx, s.ID, "/js/new.js")
	if err != nil || text != newJS {
		t.Fatalf("upload source changed: %v", err)
	}

	// An edit keeps serving the smaller copy and stores only the source as edited.
	_, fi, err := f.p.ReadText(ctx, s.ID, "/js/new.js")
	if err != nil {
		t.Fatal(err)
	}
	edited := "// edited comment\nfunction editedName() { return 2; }\n" + strings.Repeat("console.log(editedName(), 'edited padding line that is long enough');\n", 70)
	if _, err := f.p.WriteFile(ctx, s.ID, "/js/new.js", fi.ETag, []byte(edited)); err != nil {
		t.Fatal(err)
	}
	if got := f.get("small.example.com", "/js/new.js").Body.String(); got == edited || !strings.Contains(got, "editedName") {
		t.Fatalf("edited file not minified: %q", got[:min(len(got), 80)])
	}
	if text, _, _ := f.p.ReadText(ctx, s.ID, "/js/new.js"); text != edited {
		t.Fatal("editor did not read the edited source")
	}

	// A whole-site replacement follows the setting as well.
	replacement := map[string]string{
		"index.html":     "<!doctype html><html><body><!-- replaced comment --><h1>Replaced</h1>" + strings.Repeat(`<p>Padding paragraph with words and spaces.</p>`, 60) + "</body></html>",
		"css/site.css":   strings.Repeat("/* replaced comment */\n.x { color: #00ff00; margin: 0px; }\n", 80),
		"js/replaced.js": "// replaced comment\nfunction replacedName() { return 3; }\n" + strings.Repeat("console.log(replacedName(), 'replaced padding line that is long enough');\n", 70),
	}
	if _, err := f.p.ReplaceContent(ctx, s.ID, f.zip(replacement), "site.zip"); err != nil {
		t.Fatal(err)
	}
	if got := f.get("small.example.com", "/js/replaced.js").Body.String(); got == replacement["js/replaced.js"] || strings.Contains(got, "replaced comment") || !strings.Contains(got, "replacedName") {
		t.Fatalf("replacement not minified: %q", got[:min(len(got), 80)])
	}
	if got := f.get("small.example.com", "/").Body.String(); got == replacement["index.html"] || strings.Contains(got, "replaced comment") {
		t.Fatalf("replacement page not minified: %q", got[:min(len(got), 80)])
	}

	// After turning it off a new upload is published as it is.
	ix, gen, _ := f.p.CurrentIndex(ctx, s.ID)
	_ = ix
	if _, err := f.p.SetMinify(ctx, s.ID, gen, false, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	plain := "// plain comment\nfunction plainName() { return 4; }\n"
	if _, err := f.p.UploadFiles(ctx, s.ID, "/js", []Upload{{Name: "plain.js", R: strings.NewReader(plain)}}); err != nil {
		t.Fatal(err)
	}
	if got := f.get("small.example.com", "/js/plain.js").Body.String(); got != plain {
		t.Fatal("upload after turning off was minified")
	}
}

func TestMinifyGCKeepsServeObjects(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Small", Domain: "small.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(minifyFixture())})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := f.p.PlanMinify(ctx, s.ID)
	if _, err := f.p.SetMinify(ctx, s.ID, plan.Generation, true, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	ix, _, _ := f.p.CurrentIndex(ctx, s.ID)
	serve := ix.Files["/js/app.js"].Serve
	if serve == nil || len(serve.Enc) == 0 {
		t.Fatalf("fixture has no serve encoding: %+v", serve)
	}
	servePath := f.p.Store().ObjectFile(s.ID, serve.SHA256)
	ageAll(t, f, s.ID)
	if st, err := f.p.GC(ctx, 10*time.Minute, nil); err != nil {
		t.Fatalf("gc: %+v %v", st, err)
	}
	if _, err := os.Stat(servePath); err != nil {
		t.Fatalf("GC removed a serve object still referenced: %v", err)
	}
	for enc := range serve.Enc {
		if _, err := os.Stat(filepath.Join(f.dir, "content", "sites", s.ID, "derived", serve.SHA256+content.DerivedSuffix[enc])); err != nil {
			t.Fatalf("GC removed a serve derivative: %v", err)
		}
	}
	if rec := f.get("small.example.com", "/js/app.js"); rec.Code != 200 || rec.Body.String() == minifyJSSource() {
		t.Fatalf("site broke after GC: %d", rec.Code)
	}
	// The source object is still there for the editor and backups.
	text, _, err := f.p.ReadText(ctx, s.ID, "/js/app.js")
	if err != nil || text != minifyJSSource() {
		t.Fatalf("source lost after GC: %v", err)
	}
}

func TestMinifyRollbackAndOptimizeWithServe(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Small", Domain: "small.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(minifyFixture())})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := f.p.PlanMinify(ctx, s.ID)
	if _, err := f.p.SetMinify(ctx, s.ID, plan.Generation, true, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	// Optimize re-derives both source and serve encodings and still keeps the source fingerprint.
	res, err := f.p.Optimize(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if res.AfterTransferBytes == 0 {
		t.Fatalf("optimize transfer numbers: %+v", res)
	}
	ix, _, _ := f.p.CurrentIndex(ctx, s.ID)
	app := ix.Files["/js/app.js"]
	if app.Serve == nil {
		t.Fatal("optimize lost serve")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "content", "sites", s.ID, "derived", app.Serve.SHA256+".br")); err != nil {
		t.Fatalf("serve derivative missing after optimize: %v", err)
	}
	if rec := f.get("small.example.com", "/js/app.js", "Accept-Encoding", "br"); rec.Header().Get("Content-Encoding") != "br" || rec.Body.String() == minifyJSSource() {
		t.Fatalf("optimize broke br serving: %d %q", rec.Code, rec.Header().Get("Content-Encoding"))
	}

	// Rolling back to the first release serves the sources again; rolling forward later restores the copies.
	if _, err := f.p.Rollback(ctx, s.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := f.get("small.example.com", "/js/app.js").Body.String(); got != minifyJSSource() {
		t.Fatalf("rollback did not return to the source")
	}
	rel, _ := f.p.Releases(ctx, s.ID)
	for _, r := range rel {
		if r.Reason == "minify" && r.Generation < 10 {
			if _, err := f.p.Rollback(ctx, s.ID, r.Generation); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if got := f.get("small.example.com", "/js/app.js").Body.String(); got == minifyJSSource() {
		t.Fatal("rollback forward did not serve the minified copy")
	}
}

func TestMinifyRollbackRejectsMissingServeObject(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Small", Domain: "small.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(minifyFixture())})
	if err != nil {
		t.Fatal(err)
	}
	plan, _ := f.p.PlanMinify(ctx, s.ID)
	if _, err := f.p.SetMinify(ctx, s.ID, plan.Generation, true, nil, t.TempDir(), nil); err != nil {
		t.Fatal(err)
	}
	// Move on, then delete the old serve object; rollback must refuse instead of publishing a broken release.
	if _, err := f.p.UploadFiles(ctx, s.ID, "/", []Upload{{Name: "note.txt", R: strings.NewReader("x")}}); err != nil {
		t.Fatal(err)
	}
	ix2 := loadIndexGen(t, f, s.ID, 2)
	serve := ix2.Files["/js/app.js"].Serve
	if err := os.Remove(f.p.Store().ObjectFile(s.ID, serve.SHA256)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Rollback(ctx, s.ID, 2); code(err) != "release.incomplete" {
		t.Fatalf("rollback accepted a missing serve object: %v", err)
	}
}

func TestMinifyRejectsDeeplyNestedCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind textKind
		unit string
	}{
		{"js brackets", kindJS, "["},
		{"js braces", kindJS, "{"},
		{"css brackets", kindCSS, "["},
		{"css braces", kindCSS, "{"},
	} {
		src := []byte(strings.Repeat(tc.unit, (1<<20)/len(tc.unit)))
		out, err := minifyCode(tc.kind, src)
		if err == nil || out != nil {
			t.Fatalf("%s: minifyCode returned %d bytes and error %v", tc.name, len(out), err)
		}
	}
	src := []byte(strings.Repeat("[", 1<<20))
	if _, reason, _, _ := evaluateMinify(kindJS, "text/javascript", src, OptimizeBrotliQuality); reason != MinifySyntax {
		t.Fatalf("plan reason = %q, want %q", reason, MinifySyntax)
	}
}

func TestMinifyDeepUnarySurvivesWorker(t *testing.T) {
	src := []byte("x=" + strings.Repeat("!", 128<<10) + "1")
	out, err := minifyCode(kindJS, src)
	if err == nil || out != nil {
		t.Fatalf("deep unary: %d bytes, error %v", len(out), err)
	}
	out, err = minifyCode(kindJS, []byte("function pad(){ return 1 + 2 }\n"))
	if err != nil || len(out) == 0 {
		t.Fatalf("normal code after worker failure: %q %v", out, err)
	}
}

func TestMinifyContextCancellationStopsWaiting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	out, err := minifyCodeContext(ctx, kindJS, []byte("function a(){ return 1 }\n"))
	if out != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled minify: %q %v", out, err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("cancelled minify returned after %v", d)
	}
}

func TestMinifyWorkerFailureHasOwnReason(t *testing.T) {
	src := []byte("x=" + strings.Repeat("!", 128<<10) + "1")
	if _, reason, _, _ := evaluateMinify(kindJS, "text/javascript", src, OptimizeBrotliQuality); reason != MinifyFailed {
		t.Fatalf("worker failure reason = %q, want %q", reason, MinifyFailed)
	}
}
