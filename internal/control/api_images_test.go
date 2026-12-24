package control

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

func TestConvertSiteImages(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	cookie, csrf := e.login()
	ctx := context.Background()
	var picture bytes.Buffer
	if err := jpeg.Encode(&picture, image.NewGray(image.Rect(0, 0, 300, 300)), &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	site := createZipSite(t, e, cookie, csrf, "Pictures", "pictures.example.com", map[string]string{"index.html": `<img src="a.jpg">`, "a.jpg": picture.String()})
	path := "/api/sites/" + site + "/images"
	progress := func(after string) imageProgress {
		t.Helper()
		rec := e.do(req{method: "GET", path: path + "/progress?after=" + after, cookie: cookie})
		var p imageProgress
		if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || rec.Code != 200 {
			t.Fatalf("progress: %d %s", rec.Code, rec.Body.String())
		}
		return p
	}
	if p := progress("0"); p.Running || len(p.Steps) != 0 {
		t.Fatalf("before: %+v", p)
	}
	if rec := runPerfPost(t, e, cookie, csrf, path+"/stop", "{}"); rec.Code != 200 || rec.Body.String() != "{\"stopped\":false}\n" {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body.String())
	}
	if rec := runPerfPost(t, e, cookie, csrf, path, "{}"); rec.Code != 422 {
		t.Fatalf("without a plan: %d", rec.Code)
	}
	plan := e.do(req{method: "GET", path: path + "/plan", cookie: cookie})
	if plan.Code != 200 || !strings.Contains(plan.Body.String(), `"path":"/a.jpg"`) {
		t.Fatalf("plan: %d %s", plan.Code, plan.Body.String())
	}
	var planView struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(plan.Body.Bytes(), &planView); err != nil || planView.Version == "" {
		t.Fatalf("plan version: %s", plan.Body.String())
	}
	if rec := runPerfPost(t, e, cookie, csrf, path, withVersion(`{"generation":1}`, "version", planView.Version)); rec.Code != 202 {
		t.Fatalf("start: %d %s", rec.Code, rec.Body.String())
	}
	if v := getPerformance(t, e, cookie, site); !v.Pending[JobImages] || v.Images != nil {
		t.Fatalf("queued: %+v", v)
	}
	if err := e.s.jobs.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	v := getPerformance(t, e, cookie, site)
	if v.Pending[JobImages] || v.Failed[JobImages] || v.Images == nil || v.Images.Result.Converted != 1 {
		t.Fatalf("done: %+v", v)
	}
	p := progress("0")
	if p.Running || len(p.Steps) != 5 || p.Steps[4].Kind != "done" || p.Next != 5 {
		t.Fatalf("steps: %+v", p)
	}
	if p = progress("4"); len(p.Steps) != 1 {
		t.Fatalf("rest: %+v", p)
	}
	if rec := runPerfPost(t, e, cookie, csrf, "/api/sites/s_missing/images", "{}"); rec.Code != 404 {
		t.Fatalf("missing site: %d", rec.Code)
	}
}

func TestImageRunsStopAndPage(t *testing.T) {
	t.Parallel()
	var r imageRuns
	ctx, cancel := context.WithCancel(context.Background())
	r.start("s", cancel)
	for range maxImageSteps + 1 {
		r.step("s", publish.ImageStep{Kind: "convert", Done: 3, Total: 9})
	}
	if !r.stop("s") || ctx.Err() == nil {
		t.Fatal("not stopped")
	}
	r.end("s", &publish.ImageStep{Kind: "stopped"})
	first := r.after("s", 0)
	rest := r.after("s", first.Next)
	if len(first.Steps) != maxImageSteps || !first.Running || len(rest.Steps) != 2 || rest.Running || rest.Steps[1].Done != 3 {
		t.Fatalf("%d then %+v", len(first.Steps), rest)
	}
	if r.stop("s") {
		t.Fatal("stopped what had ended")
	}
}
