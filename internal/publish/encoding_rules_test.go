package publish

import (
	"context"
	"strings"
	"testing"
)

// The cases around an encoding that go wrong easily on old sites.
func TestEncodingOfOldSites(t *testing.T) {
	f, ctx := newFx(t), context.Background()
	ascii1254 := `<html><head><meta charset="windows-1254"><title>x</title></head><body>&#351;` + strings.Repeat("<!-- note --> ", 60) + `<script src="a.js"></script></body></html>`
	files := map[string]string{
		"index.html": `<html><head><META HTTP-EQUIV=Content-Type CONTENT="text/html; charset = iso-8859-9"></head><body>` + "\xfe</body></html>",
		"ascii.html": ascii1254,
		"plain.html": "<p>plain</p>",
		"a.js":       "var s = '\xfe\xf0';",
		"jp.html":    `<meta charset="iso-2022-jp"><p>` + "\x1b$B$\"\x1b(B</p>",
		"u16.html":   `<meta charset="utf-16"><p>plain</p>`,
		"tr.txt":     "\xc5\x9f",
	}
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Old", Domain: "old.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files)})
	if err != nil {
		t.Fatal(err)
	}
	is := func(path, want string) {
		t.Helper()
		if got := f.get("old.example.com", path).Header().Get("Content-Type"); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	is("/", "text/html; charset=windows-1254")
	// Only ASCII, but its script has no name of its own and takes the encoding of the page.
	is("/ascii.html", "text/html; charset=windows-1254")
	is("/a.js", "text/javascript")
	is("/plain.html", "text/html; charset=utf-8")
	is("/jp.html", "text/html; charset=iso-2022-jp")
	is("/u16.html", "text/html; charset=utf-8")

	// Another name does not lose the encoding.
	if err := f.p.Rename(ctx, s.ID, "/ascii.html", "/renamed.html"); err != nil {
		t.Fatal(err)
	}
	is("/renamed.html", "text/html; charset=windows-1254")
	if err := f.p.Rename(ctx, s.ID, "/tr.txt", "/tr.html"); err != nil {
		t.Fatal(err)
	}
	is("/tr.html", "text/html; charset=utf-8")

	// The smaller copy must not write the letter behind &#351; as UTF-8 into such a page.
	if res, err := f.p.SetMinify(ctx, s.ID, 0, true, nil, t.TempDir(), nil); err != nil || res.Skipped[MinifyEncoding] < 3 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := f.get("old.example.com", "/renamed.html").Body.String(); got != ascii1254 {
		t.Fatalf("changed: %s", got)
	}

	// Saying UTF-8 in the editor makes it UTF-8.
	text, info, err := f.p.ReadText(ctx, s.ID, "/index.html")
	if err != nil || !strings.Contains(text, "\u015f") {
		t.Fatalf("%q %v", text, err)
	}
	if _, err := f.p.WriteFile(ctx, s.ID, "/index.html", info.ETag, []byte(strings.Replace(text, "iso-8859-9", "utf-8", 1)+"\u4e2d")); err != nil {
		t.Fatal(err)
	}
	is("/", "text/html; charset=utf-8")
	if got := f.get("old.example.com", "/").Body.String(); !strings.Contains(got, "\u015f</body></html>\u4e2d") {
		t.Fatalf("%q", got)
	}
}
