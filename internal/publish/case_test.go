package publish

import (
	"context"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// A site from a Windows server: what worked there in any spelling goes on working.
func TestUpperAndLowerCase(t *testing.T) {
	f, ctx := newFx(t), context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Case", Domain: "case.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(map[string]string{
		"index.html":      `<img src="Images/Logo.png"><img src="gone.png"><a href="Hakkimizda">x</a><a href="images/logo.png">x</a>`,
		"images/logo.png": "png", "hakkimizda/index.html": "about", "docs/\u00dcr\u00fcn Listesi.html": "list", "Real.html": "real",
	})})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.p.SetRedirects(ctx, s.ID, []content.Redirect{{From: "/urun.asp", To: "/Real.html", Code: 301}}, false); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"/Images/Logo.png?v=2":                "/images/logo.png?v=2",
		"/HAKKIMIZDA":                         "/hakkimizda/",
		"/Hakkimizda/":                        "/hakkimizda/",
		"/INDEX.HTML":                         "/index.html",
		"/Docs/%C3%BCr%C3%BCn%20listesi.html": "/docs/%C3%9Cr%C3%BCn%20Listesi.html",
		"/Urun.ASP?id=15":                     "/Real.html?id=15",
	} {
		if r := f.get("case.example.com", from); r.Code != 301 || r.Header().Get("Location") != to {
			t.Errorf("%s: %d %q, want %q", from, r.Code, r.Header().Get("Location"), to)
		}
	}
	for path, code := range map[string]int{"/images/logo.png": 200, "/hakkimizda/": 200, "/Real.html": 200, "/Gone.png": 404, "/Images/": 404} {
		if r := f.get("case.example.com", path); r.Code != code {
			t.Errorf("%s: %d, want %d", path, r.Code, code)
		}
	}
	a, err := f.p.Analyze(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.MissingReferences) != 1 || a.MissingReferences[0].Target != "gone.png" || len(a.CaseLinks) != 2 ||
		a.CaseLinks[0].Actual != "/images/logo.png" || a.CaseLinks[1].Actual != "/hakkimizda/" {
		t.Fatalf("missing %+v, case %+v", a.MissingReferences, a.CaseLinks)
	}
}

func TestFoldLeavesOutWhatIsNotClear(t *testing.T) {
	f := content.Fold(&content.Index{Files: map[string]*content.Entry{"/a.png": {}, "/A.png": {}, "/b.png": {}}})
	if f.File("/A.PNG") != "" || f.File("/B.png") != "/b.png" {
		t.Fatalf("%q %q", f.File("/A.PNG"), f.File("/B.png"))
	}
}
