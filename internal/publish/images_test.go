package publish

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"maps"
	"slices"
	"strings"
	"testing"
)

func testJPEG(t *testing.T, seed int) string {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 320, 240))
	for y := range 240 {
		for x := range 320 {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x + seed), uint8(y), uint8(x * y / 300), 255})
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestConvertImages(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	const index = `<!doctype html><head>
<meta property="og:image" content="/img/hero.jpg"><link rel="icon" href="img/icon.jpg">
<link rel="preload" as="image" href="img/hero.jpg"><link rel=stylesheet href=css/site.css>
<style>.a{background:url(img/hero.jpg)}</style></head>
<!-- <img src="img/hero.jpg"> -->
<p>The file img/hero.jpg is nice, "img/hero.jpg" too.</p>
<img src="img/hero.jpg?v=2" srcset="img/hero.jpg 1x, /img/big.jpg 2x" alt='x'>
<a href=/img/big.jpg>big</a> <img src="img/my photo.jpg"> <img src="img/my%20photo.jpg"> <img src="/missing.jpg">
<img src="https://other.example/img/hero.jpg"> <img src="img/broken.jpg">
<script>const list = ["img/hero.jpg", 'shop/item.jpg', base + '/hero.jpg', "see img/hero.jpg"]</script>
<script src="js/pinned.js" integrity="sha384-x"></script><script src="js/app.js"></script>`
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Pictures", Domain: "pictures.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(map[string]string{
		"index.html": index, "img/hero.jpg": testJPEG(t, 1), "img/big.jpg": testJPEG(t, 2), "img/big.webp": "somebody else's", "img/icon.jpg": testJPEG(t, 3),
		"img/my photo.jpg": testJPEG(t, 4), "img/photo.jpg": testJPEG(t, 5), "img/unused.jpg": testJPEG(t, 6), "img/broken.jpg": "not a picture",
		"css/site.css": `a{background:url("../img/hero.jpg")} b{background:url(/img/big.jpg)}`,
		"js/app.js":    `show("/img/hero.jpg"); show("img/big.jpg"); show("item.jpg")`,
		"js/pinned.js": `show("/img/only.jpg")`, "img/only.jpg": testJPEG(t, 7),
		"shop/index.html": `<img src="../img/hero.jpg"><img src="item.jpg">`, "shop/item.jpg": testJPEG(t, 8),
		"old/index.html": `<base href="/elsewhere/"><img src="img/hero.jpg">`,
	})})
	if err != nil {
		t.Fatal(err)
	}
	text := func(path string) string {
		t.Helper()
		rec := f.get("pictures.example.com", path)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	var steps []ImageStep
	res, err := f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{}, func(s ImageStep) { steps = append(steps, s) })
	if err != nil {
		t.Fatal(err)
	}
	want := `<!doctype html><head>
<meta property="og:image" content="/img/hero.jpg"><link rel="icon" href="img/icon.jpg">
<link rel="preload" as="image" href="img/hero.webp"><link rel=stylesheet href=css/site.css>
<style>.a{background:url(img/hero.webp)}</style></head>
<!-- <img src="img/hero.jpg"> -->
<p>The file img/hero.jpg is nice, "img/hero.jpg" too.</p>
<img src="img/hero.webp?v=2" srcset="img/hero.webp 1x, /img/big.jpg.webp 2x" alt='x'>
<a href=/img/big.jpg.webp>big</a> <img src="img/my photo.jpg"> <img src="img/my%20photo.webp"> <img src="/missing.jpg">
<img src="https://other.example/img/hero.jpg"> <img src="img/broken.jpg">
<script>const list = ["img/hero.webp", 'shop/item.webp', base + '/hero.jpg', "see img/hero.jpg"]</script>
<script src="js/pinned.js" integrity="sha384-x"></script><script src="js/app.js"></script>`
	if got := text("/"); got != want {
		t.Fatalf("page:\n%s", got)
	}
	for path, want := range map[string]string{
		"/css/site.css": `a{background:url("../img/hero.webp")} b{background:url(/img/big.jpg.webp)}`,
		"/js/app.js":    `show("/img/hero.webp"); show("img/big.jpg.webp"); show("item.webp")`,
		"/js/pinned.js": `show("/img/only.jpg")`,
		"/shop/":        `<img src="../img/hero.webp"><img src="item.webp">`,
		"/old/":         `<base href="/elsewhere/"><img src="img/hero.jpg">`,
		"/img/big.webp": "somebody else's",
	} {
		if got := text(path); got != want {
			t.Errorf("%s: %s", path, got)
		}
	}
	if rec := f.get("pictures.example.com", "/img/hero.webp"); rec.Code != 200 || rec.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("copy: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if text("/img/hero.jpg") != testJPEG(t, 1) {
		t.Fatal("the original changed")
	}
	if f.get("pictures.example.com", "/img/unused.webp").Code != 404 {
		t.Fatal("an image no file names was converted")
	}
	if res.Converted != 4 || res.Generation != 2 || res.After >= res.Before || res.Files != 4 || res.Skipped["format"] != 1 || res.Skipped["pinned"] != 1 {
		t.Fatalf("%+v", res)
	}
	if len(res.Pages) == 0 || res.Pages[0].Path != "/index.html" || res.Pages[0].After >= res.Pages[0].Before {
		t.Fatalf("pages: %+v", res.Pages)
	}
	if steps[0].Kind != "scan" || steps[len(steps)-1].Kind != "done" || steps[len(steps)-2].Kind != "publish" {
		t.Fatalf("steps: %+v", steps)
	}
	for i, st := range steps {
		if i > 0 && st.Done < steps[i-1].Done || st.Total != res.Used {
			t.Fatalf("progress goes back: %+v", steps)
		}
	}

	// Nothing is left to do, so nothing is published.
	again, err := f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{}, func(ImageStep) {})
	if err != nil || again.Converted != 0 || again.Generation != 2 {
		t.Fatalf("again: %+v %v", again, err)
	}
	// The release before brings the names back.
	if _, err := f.p.Rollback(ctx, s.ID, 1); err != nil {
		t.Fatal(err)
	}
	if got := text("/"); got != index {
		t.Fatalf("after the rollback:\n%s", got)
	}
}

func TestConvertImagesGivesWayToAPublication(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Busy", Domain: "busy.example.com", ExpiresOn: "2027-12-17",
		ZipPath: f.zip(map[string]string{"index.html": `<img src="a.jpg">`, "a.jpg": testJPEG(t, 1)})})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{}, func(st ImageStep) {
		if st.Kind == "convert" { // the site is not locked meanwhile
			_, fi, _ := f.p.ReadText(ctx, s.ID, "/index.html")
			if _, err := f.p.WriteFile(ctx, s.ID, "/index.html", fi.ETag, []byte("new")); err != nil {
				t.Error(err)
			}
		}
	})
	if code(err) != "site.conflict" || f.get("busy.example.com", "/").Body.String() != "new" {
		t.Fatalf("%v", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{}, func(ImageStep) {}); err == nil {
		t.Fatal("not stopped")
	}
}

func TestScriptNamesThatMayMeanSeveralFiles(t *testing.T) {
	refs := findImageRefs("/app.js", []byte(`x("a.jpg")`), []string{"/", "/shop"})
	files := []string{"/a.jpg", "/shop/a.jpg"}
	exists := func(p string) bool { return slices.Contains(files, p) }
	for want, converted := range map[string]map[string]string{
		`x("a.webp")`: {"/a.jpg": "/a.webp", "/shop/a.jpg": "/shop/a.webp"},
		`x("a.jpg")`:  {"/a.jpg": "/a.webp"}, // the other one was left alone
	} {
		if got, _ := replaceImageRefs([]byte(`x("a.jpg")`), refs, converted, exists); string(got) != want {
			t.Errorf("%v: %s", slices.Collect(maps.Keys(converted)), got)
		}
	}
	if got, _ := replaceImageRefs([]byte(`x("a.jpg")`), refs, map[string]string{"/a.jpg": "/a.webp", "/shop/a.jpg": "/shop/a.jpg.webp"}, exists); !strings.Contains(string(got), `"a.jpg"`) {
		t.Errorf("two endings: %s", got)
	}
}

func TestPlanThenConvertOnlyWhatWasChosen(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Chosen", Domain: "chosen.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(map[string]string{
		"index.html": `<img src="a.jpg"><img src="b.jpg"><img src="c.jpg"><img src="gone.jpg">`,
		"app.js":     `x("/a.jpg"); x("/d.jpg")`, "text.html": "no pictures",
		"a.jpg": testJPEG(t, 1), "b.jpg": testJPEG(t, 2), "c.jpg": testJPEG(t, 3), "d.jpg": testJPEG(t, 4),
	})})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanImages(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != 1 || len(plan.Images) != 4 || !slices.Equal(plan.Images[0].Files, []string{"/app.js", "/index.html"}) ||
		len(plan.Files) != 2 || !slices.Equal(plan.Files[1].Images, []string{"/a.jpg", "/b.jpg", "/c.jpg"}) {
		t.Fatalf("%+v", plan)
	}
	res, err := f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{Generation: 1, KeepImages: []string{"/b.jpg"}, KeepFiles: []string{"/app.js"}}, func(ImageStep) {})
	if err != nil || res.Converted != 2 || res.Skipped["chosen"] != 2 || res.Files != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.get("chosen.example.com", "/").Body.String(); got != `<img src="a.webp"><img src="b.jpg"><img src="c.webp"><img src="gone.jpg">` {
		t.Fatal(got)
	}
	if got := f.get("chosen.example.com", "/app.js").Body.String(); got != `x("/a.jpg"); x("/d.jpg")` {
		t.Fatal(got)
	}
	// The plan was for what is no longer there.
	if _, err := f.p.ConvertImages(ctx, s.ID, t.TempDir(), ImagesChoice{Generation: 1}, func(ImageStep) {}); code(err) != "site.conflict" {
		t.Fatalf("old plan: %v", err)
	}
}

func TestPlanNamesImagesNoPageUses(t *testing.T) {
	f := newFx(t)
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: "Unused", Domain: "unused.example.com", ExpiresOn: "2027-12-17", ZipPath: f.zip(map[string]string{
		"index.html": `<link rel="icon" href="icon.png"><img src="a.jpg"><img src="done.webp">`,
		"a.jpg":      testJPEG(t, 1), "icon.png": "png", "new.JPG": testJPEG(t, 2), "done.jpg": testJPEG(t, 3), "done.webp": "webp",
	})})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanImages(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, u := range plan.Unused {
		got[u.Path] = u.Reason
	}
	if len(plan.Images) != 1 || plan.UnusedTotal != 2 || !maps.Equal(got, map[string]string{"/icon.png": "elsewhere", "/new.JPG": "unused"}) {
		t.Fatalf("%+v", plan)
	}
}
