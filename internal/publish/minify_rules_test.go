package publish

import (
	"context"
	"strings"
	"testing"
)

// What must stay right around the smaller copies: each case broke pages or showed a wrong setting.
func TestMinifyStaysSafe(t *testing.T) {
	ctx := context.Background()
	js := "// " + strings.Repeat("a long comment ", 60) + "\nfunction greet(person) {\n  return 'hello ' + person;\n}\n"
	page := "<!doctype html><html><head><title>x</title></head><body><script src=\"app.js\"></script><script src=\"keep.js\"></script>\n\n<div>a</div>\n\n<div>b</div>" +
		strings.Repeat("<!-- note -->", 40) + "</body></html>"
	turkish := "// " + strings.Repeat("a comment ", 60) + "\nvar s = '\xfe\xfd\xf0';\n" // windows-1254
	f := newFx(t)
	create := func(files map[string]string) string {
		s, _, err := f.p.Create(ctx, CreateInput{Name: "Safe", Domain: "safe.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files)})
		if err != nil {
			t.Fatal(err)
		}
		return s.ID
	}
	files := map[string]string{"index.html": page, "app.js": js, "keep.js": js + "//", "old.js": turkish, "a.jpg": testJPEG(t, 1)}
	id := create(files)
	get := func(path string) string { t.Helper(); return f.get("safe.example.com", path).Body.String() }
	setting := func(want bool) {
		t.Helper()
		if on, err := f.p.MinifyEnabled(ctx, id); err != nil || on != want {
			t.Fatalf("setting %v %v, want %v", on, err, want)
		}
	}
	res, err := f.p.SetMinify(ctx, id, 0, true, []string{"/keep.js"}, t.TempDir(), nil)
	if err != nil || res.Skipped[MinifyEncoding] != 1 || res.Skipped[MinifyChosen] != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if get("/old.js") != turkish {
		t.Fatal("a file that is not UTF-8 was changed")
	}
	if got := get("/"); !strings.Contains(got, "</div> <div>") && !strings.Contains(got, "</div>\n<div>") {
		t.Fatalf("the space between two blocks is gone: %s", got)
	}

	// A new upload leaves out what the person left out.
	if _, err := f.p.DeployContent(ctx, id, f.zip(files), "replace", ""); err != nil {
		t.Fatal(err)
	}
	if get("/app.js") == js || get("/keep.js") != files["keep.js"] {
		t.Fatal("the upload did not follow the choice")
	}
	_, minified, err := f.p.CurrentIndex(ctx, id)
	if err != nil {
		t.Fatal(err)
	}

	// A page that now names the script with a checksum gets exactly the script it names.
	withSum := strings.Replace(page, `src="app.js"`, `src="app.js" integrity="sha384-x"`, 1)
	if _, err := f.p.DeployContent(ctx, id, f.zip(files), "replace", ""); err != nil {
		t.Fatal(err)
	}
	_, info, err := f.p.ReadText(ctx, id, "/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.WriteFile(ctx, id, "/index.html", info.ETag, []byte(withSum)); err != nil {
		t.Fatal(err)
	}
	if get("/app.js") != js {
		t.Fatal("a script with a checksum is sent in another form")
	}

	// Going back takes the setting along, in both directions.
	if _, err := f.p.Rollback(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	setting(false)
	if _, err := f.p.Rollback(ctx, id, minified); err != nil {
		t.Fatal(err)
	}
	setting(true)

	// Pages rewritten for WebP pictures stay small.
	withPicture := map[string]string{"index.html": strings.Replace(page, "<div>a</div>", `<img src="a.jpg">`, 1), "app.js": js, "a.jpg": files["a.jpg"]}
	if _, err := f.p.DeployContent(ctx, id, f.zip(withPicture), "replace", ""); err != nil {
		t.Fatal(err)
	}
	if res, err := f.p.ConvertImages(ctx, id, t.TempDir(), ImagesChoice{}, func(ImageStep) {}); err != nil || res.Converted != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := get("/"); !strings.Contains(got, "a.webp") || strings.Contains(got, "<!-- note -->") {
		t.Fatalf("after WebP: %s", got)
	}
}

// Scripts written without semicolons: a line end is only dropped where that changes nothing.
func TestMinifyKeepsTheMeaningOfLineEnds(t *testing.T) {
	for src, want := range map[string]string{
		"var a = 1\nvar b = 2\n":                      "var a=1,b=2;\n",
		"var c = a\n+ b\n":                            "var c=a+b;\n",
		"let y = x\n++x\n":                            "let y=x;++x;\n",
		"function f() {\n  return\n  { v: 1 }\n}\n":   "function f(){}\n",
		"var g = f\n(function () { run() })\n":        "var g=f(function(){run()});\n",
		"if (a) b()\nelse c()\nd()\n":                 "a?b():c(),d();\n",
		"var s = `one\n  two`\n":                      "var s=`one\n  two`;\n",
		"for (;;) {\n  if (a) break\n  else b()\n}\n": "for(;!a;)b();\n",
	} {
		if got, err := minifyCode(kindJS, []byte(src)); err != nil || string(got) != want {
			t.Errorf("%q: %q %v, want %q", src, got, err, want)
		}
	}
	if _, reason, _, _ := evaluateMinify(kindJS, "", []byte("var a = 1\nvar b = ;\n"), OptimizeBrotliQuality); reason != MinifySyntax {
		t.Errorf("a script that does not parse: %q", reason)
	}
}
