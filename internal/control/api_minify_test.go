package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func minifyTestFiles() map[string]string {
	var css strings.Builder
	for i := 0; i < 60; i++ {
		css.WriteString("/* style comment */\n.card { margin: 0px; padding: 0px; color: #ff0000; }\n")
	}
	var js strings.Builder
	js.WriteString("// app comment\nfunction topLevelName(value) {\n  const localValue = 40 + 2;\n  return value + localValue;\n}\n")
	for i := 0; i < 70; i++ {
		js.WriteString("console.log(topLevelName('hello'), 'padding line that stays in the script');\n")
	}
	var pinned strings.Builder
	pinned.WriteString("function pinnedName() { return 'pinned'; }\n")
	for i := 0; i < 60; i++ {
		pinned.WriteString("console.log(pinnedName(), 'pinned padding line that stays');\n")
	}
	var broken strings.Builder
	broken.WriteString("function broken( {\n")
	for i := 0; i < 70; i++ {
		broken.WriteString("// broken padding line\n")
	}
	return map[string]string{
		"index.html":   `<script src="js/pinned.js" integrity="sha384-x"></script><script src="js/app.js"></script><p class="lead">Hello <span>a</span> <span>b</span></p>` + strings.Repeat(`<p class="copy">Padding paragraph text here.</p>`, 40),
		"js/app.js":    js.String(),
		"js/pinned.js": pinned.String(),
		"js/broken.js": broken.String(),
		"css/site.css": css.String(),
	}
}

func TestMinifyAPI(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	siteID := createZipSite(t, e, cookie, csrf, "Small", "small.example.com", minifyTestFiles())
	base := "/api/sites/" + siteID + "/minify"
	put := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		return e.do(req{method: "PUT", path: base, cookie: cookie, csrf: csrf, origin: origin, body: body})
	}
	planRec := e.do(req{method: "GET", path: base + "/plan", cookie: cookie})
	if planRec.Code != 200 {
		t.Fatalf("plan: %d %s", planRec.Code, planRec.Body.String())
	}
	var plan publish.MinifyPlan
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil || plan.Generation != 1 || plan.Enabled || len(plan.Files) == 0 || plan.Before <= plan.After {
		t.Fatalf("plan: %v %+v", err, plan)
	}
	if strings.Contains(planRec.Body.String(), `"files":null`) {
		t.Fatalf("plan files is null: %s", planRec.Body.String())
	}

	// Malformed bodies and a stale plan are refused.
	if rec := put(`{"generation":1,"keep_files":[]}`); rec.Code != 422 || errCode(t, rec) != "request.invalid_form" {
		t.Fatalf("missing enabled: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(withVersion(`{"generation":99,"enabled":true,"keep_files":[]}`, "version", plan.Version)); rec.Code != http.StatusConflict || errCode(t, rec) != "version.conflict" {
		t.Fatalf("stale plan: %d %s", rec.Code, rec.Body.String())
	}
	if rec := put(`{"generation":1,"enabled":true,"keep_files":["not a path"]}`); rec.Code != 422 {
		t.Fatalf("bad keep path: %d", rec.Code)
	}
	if p := progressOf(t, e, cookie, base, "0"); p.Running || len(p.Steps) != 0 {
		t.Fatalf("progress before: %+v", p)
	}

	if rec := put(withVersion(`{"generation":1,"enabled":true,"keep_files":["/js/pinned.js"]}`, "version", plan.Version)); rec.Code != 202 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	v := getPerformance(t, e, cookie, siteID)
	if !v.Pending[JobMinify] || v.Failed[JobMinify] || v.MinifyEnabled || v.Minify != nil {
		t.Fatalf("queued: %+v", v)
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v = getPerformance(t, e, cookie, siteID)
	if v.Pending[JobMinify] || v.Failed[JobMinify] || !v.MinifyEnabled || v.Minify == nil {
		t.Fatalf("done: %+v", v)
	}
	res := v.Minify.Result
	if !res.Enabled || res.Generation != 2 || res.Files == 0 || res.BeforeBytes <= res.AfterBytes ||
		res.Skipped[publish.MinifyChosen] != 1 || res.Skipped[publish.MinifySyntax] != 1 {
		t.Fatalf("result: %+v", res)
	}
	p := progressOf(t, e, cookie, base, "0")
	if p.Running || len(p.Steps) == 0 || p.Steps[0].Kind != "scan" || p.Steps[len(p.Steps)-1].Kind != "done" || p.Steps[len(p.Steps)-2].Kind != "publish" {
		t.Fatalf("steps: %+v", p)
	}
	// The plan reflects the setting now and the release reason is minify.
	planRec = e.do(req{method: "GET", path: base + "/plan", cookie: cookie})
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil || plan.Generation != 2 || !plan.Enabled {
		t.Fatalf("plan after enable: %v %+v", err, plan)
	}
	rels, err := e.s.pub.Releases(ctx, siteID)
	if err != nil || len(rels) < 2 || rels[0].Reason != "minify" {
		t.Fatalf("releases: %v %+v", err, rels)
	}

	// Turning off is a release and restores the source serving.
	if rec := put(withVersion(`{"generation":2,"enabled":false,"keep_files":[]}`, "version", plan.Version)); rec.Code != 202 {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body.String())
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v = getPerformance(t, e, cookie, siteID)
	if v.Pending[JobMinify] || v.Failed[JobMinify] || v.MinifyEnabled || v.Minify == nil || v.Minify.Result.Enabled || v.Minify.Result.Generation != 3 {
		t.Fatalf("disabled: %+v", v)
	}
	rels, _ = e.s.pub.Releases(ctx, siteID)
	if rels[0].Reason != "minify_off" {
		t.Fatalf("off release: %+v", rels[0])
	}

	// A site changed before its queued job runs fails with site.conflict; the setting stays as it was.
	planRec = e.do(req{method: "GET", path: base + "/plan", cookie: cookie})
	if err := json.Unmarshal(planRec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if rec := put(withVersion(`{"generation":3,"enabled":true,"keep_files":[]}`, "version", plan.Version)); rec.Code != 202 {
		t.Fatalf("queue: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.s.pub.UploadFiles(ctx, siteID, "/js", []publish.Upload{{Name: "later.js", R: strings.NewReader("// later\nconsole.log('later')\n")}}); err != nil {
		t.Fatal(err)
	}
	_ = e.s.jobs.RunOnce(ctx)
	v = getPerformance(t, e, cookie, siteID)
	if !v.Failed[JobMinify] || v.MinifyEnabled {
		t.Fatalf("conflict job: %+v", v)
	}
	if p = progressOf(t, e, cookie, base, "0"); len(p.Steps) == 0 || p.Steps[len(p.Steps)-1].Kind != "error" || p.Steps[len(p.Steps)-1].Reason != "site.conflict" {
		t.Fatalf("conflict steps: %+v", p)
	}

	for _, path := range []string{"/api/sites/s_missing/minify/plan", "/api/sites/s_missing/minify/progress"} {
		if rec := e.do(req{method: "GET", path: path, cookie: cookie}); rec.Code != 404 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
	if rec := e.do(req{method: "PUT", path: "/api/sites/s_missing/minify", cookie: cookie, csrf: csrf, origin: origin, body: `{"generation":1,"enabled":true,"keep_files":[]}`}); rec.Code != 404 {
		t.Fatalf("missing put: %d", rec.Code)
	}
}

func progressOf(t *testing.T, e *env, cookie *http.Cookie, base, after string) minifyProgress {
	t.Helper()
	rec := e.do(req{method: "GET", path: base + "/progress?after=" + after, cookie: cookie})
	var p minifyProgress
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
		t.Fatalf("progress: %d %s", rec.Code, rec.Body.String())
	}
	return p
}

func TestMinifyRunsPage(t *testing.T) {
	t.Parallel()
	var r minifyRuns
	r.start("s")
	for range maxMinifySteps + 1 {
		r.step("s", publish.MinifyStep{Kind: "minify", Done: 3, Total: 9})
	}
	r.end("s", &publish.MinifyStep{Kind: "done"})
	first := r.after("s", 0)
	rest := r.after("s", first.Next)
	if len(first.Steps) != maxMinifySteps || !first.Running || len(rest.Steps) != 2 || rest.Running || rest.Steps[1].Done != 3 {
		t.Fatalf("%d then %+v", len(first.Steps), rest)
	}
}
