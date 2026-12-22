package publish

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestScanReferencesIsCappedPerPage(t *testing.T) {
	var b strings.Builder
	for i := 0; i < maxAnalyzeRefsPerPage*2; i++ {
		fmt.Fprintf(&b, `<img src="/img-%d.png">`, i)
	}
	refs := scanReferences([]byte(b.String()), true, false)
	if len(refs) != maxAnalyzeRefsPerPage {
		t.Fatalf("references from a huge page: %d, want %d", len(refs), maxAnalyzeRefsPerPage)
	}
	css := strings.Repeat(`a{background:url(/a.png)}`, maxAnalyzeRefsPerPage)
	if got := scanReferences([]byte(css), false, true); len(got) != maxAnalyzeRefsPerPage {
		t.Fatalf("CSS references: %d, want %d", len(got), maxAnalyzeRefsPerPage)
	}
}

func TestAnalyzeReportsReferencesPastOldSiteCap(t *testing.T) {
	f := newFx(t)
	pages := map[string]string{"style.css": "body{color:red}", "index.html": `<a href="/p000.html">x</a>`}
	for i := 0; i < 90; i++ {
		pages[fmt.Sprintf("p%03d.html", i)] = strings.Repeat(`<a href="/style.css">x</a>`, 60)
	}
	pages["zz-last.html"] = strings.Repeat(`<a href="/style.css">x</a>`, 60) + `<img src="/missing.png">`
	site, _, err := f.p.Create(context.Background(), CreateInput{
		Name: "Many Pages", Domain: "many.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(pages),
	})
	if err != nil {
		t.Fatal(err)
	}
	a, err := f.p.Analyze(context.Background(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range a.MissingReferences {
		if m.From == "/zz-last.html" && m.Target == "/missing.png" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("missing reference on the last page not reported: %+v", a.MissingReferences)
	}
}
