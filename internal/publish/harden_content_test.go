package publish

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFindFormsCapsMalformedPage(t *testing.T) {
	text := []byte("<html>" + strings.Repeat("<form><input name=a>", (1<<20)/20))
	start := time.Now()
	forms := findForms("/index.html", text, func(string) bool { return false })
	if len(forms) == 0 || len(forms) > maxFormsPerPage {
		t.Fatalf("forms = %d, want 1..%d", len(forms), maxFormsPerPage)
	}
	for _, f := range forms {
		if len(f.Fields) > 40 {
			t.Fatalf("form %d has %d fields", f.Index, len(f.Fields))
		}
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("unclosed forms took %v", d)
	}
}

func TestPlanFormsCapsForms(t *testing.T) {
	f := newFx(t)
	files := map[string]string{"index.html": "<html><body>hi</body></html>"}
	for i := 0; i < 8; i++ {
		files[fmt.Sprintf("p%d.html", i)] = "<html><body>" + strings.Repeat("<form></form>", 250) + "</body></html>"
	}
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: "Forms", Domain: "forms.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files)})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	plan, err := f.p.PlanForms(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Forms) != maxFormsPerPlan {
		t.Fatalf("forms = %d, want %d", len(plan.Forms), maxFormsPerPlan)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("PlanForms took %v", d)
	}
}

func TestHTMLScannersHandleUnclosedConstructs(t *testing.T) {
	units := []string{"<!--<b>", "<script>", "<style>", "<!--", "<a b"}
	for _, unit := range units {
		text := []byte(strings.Repeat(unit, (1<<20)/len(unit)))
		start := time.Now()
		htmlPartRe.FindAllIndex(text, -1)
		pinnedFiles("/index.html", text)
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("%q took %v", unit, d)
		}
	}
}

func TestPlanImagesBoundsManyNamesAndDirectories(t *testing.T) {
	f := newFx(t)
	files := map[string]string{
		"index.html": "<h1>x</h1>",
		"a.js":       strings.Repeat(`"a.png`, (1<<20)/6) + `"`,
	}
	for i := 0; i < 100; i++ {
		files[fmt.Sprintf("d%d/x.html", i)] = "<h1>x</h1>"
	}
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: "Images", Domain: "images.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files)})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	plan, err := f.p.PlanImages(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 0 || len(plan.Images) != 0 {
		t.Fatalf("missing images were planned: %+v", plan)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("PlanImages took %v", d)
	}
}
