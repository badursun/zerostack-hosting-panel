package publish

import (
	"context"
	"testing"
)

// An SVG noise filter inside a data: URI holds url(%23noise); it points into the SVG itself,
// so it is no missing file. Real missing files next to it are still reported.
func TestAnalyzeIgnoresFragmentsAndDataURIsInCSS(t *testing.T) {
	noise := `body{background-image:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg'%3E%3Cfilter id='noise'%3E%3CfeTurbulence baseFrequency='0.8'/%3E%3C/filter%3E%3Crect width='100%25' height='100%25' filter='url(%23noise)'/%3E%3C/svg%3E")}`
	otherQuote := `.a{background:url('data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg"%3E%3Crect filter="url(%23grain)" fill="url(/inner.png)"/%3E%3C/svg%3E')}`
	fragments := `.b{filter:url(#blur)}.c{filter:url(%23glow)}.d{mask:url("%23Mask")}`
	missing := `.e{background:url(/img/x.png)}.f{background:url( "/img/y.png" )}`
	f := newFx(t)
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Noise", Domain: "noise.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{
			"index.html": `<!doctype html><html><head><meta charset="utf-8"><link rel="stylesheet" href="/style.css"><style>` + noise + `</style></head><body></body></html>`,
			"style.css":  noise + otherQuote + fragments + missing,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range a.MissingReferences {
		got[m.From+" -> "+m.Target] = true
	}
	want := map[string]bool{"/style.css -> /img/x.png": true, "/style.css -> /img/y.png": true}
	if len(got) != len(want) {
		t.Fatalf("missing references: %+v, want only %v", a.MissingReferences, want)
	}
	for k := range want {
		if !got[k] {
			t.Fatalf("missing reference %q not reported: %+v", k, a.MissingReferences)
		}
	}
}

func TestResolveReferenceIgnoresEncodedFragments(t *testing.T) {
	for _, ref := range []string{"#noise", "%23noise", "%23Noise", " %23x"} {
		if got, ok := resolveReference("/index.html", ref); ok {
			t.Fatalf("resolveReference(%q) = %q, want ignored", ref, got)
		}
	}
	// A "#" encoded inside a file name is still a file.
	if got, ok := resolveReference("/index.html", "img/a%23b.png"); !ok || got != "/img/a#b.png" {
		t.Fatalf("encoded # in a file name: %q %v", got, ok)
	}
}

// /about is served from about.html, so a link to it is no missing file; an address with both
// about.html and about/index.html is reported once.
func TestAnalyzeExtensionlessLinksAndDoublePages(t *testing.T) {
	f := newFx(t)
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Clean URLs", Domain: "clean.example.com", ExpiresOn: "2030-01-01",
		ZipPath: f.zip(map[string]string{
			"index.html":      `<!doctype html><html><head><meta charset="utf-8"></head><body><a href="/about">a</a><a href="team">t</a><a href="/gone">g</a></body></html>`,
			"about.html":      `<!doctype html><html><head><meta charset="utf-8"></head><body>About</body></html>`,
			"team.html":       `<!doctype html><html><head><meta charset="utf-8"></head><body>Team</body></html>`,
			"team/index.html": `<!doctype html><html><head><meta charset="utf-8"></head><body>Team folder</body></html>`,
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.MissingReferences) != 1 || a.MissingReferences[0].Path != "/gone" {
		t.Fatalf("missing references: %+v, want only /gone", a.MissingReferences)
	}
	if len(a.DoublePages) != 1 || a.DoublePages[0] != (DoublePage{Path: "/team", HTML: "/team.html", Index: "/team/index.html"}) {
		t.Fatalf("double pages: %+v", a.DoublePages)
	}
}
