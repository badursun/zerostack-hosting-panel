package publish

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestFindFormsCapsMalformedPage(t *testing.T) {
	text := []byte("<html>" + strings.Repeat("<form><input name=a>", (64<<10)/20))
	forms := findForms("/index.html", text, func(string) bool { return false })
	if len(forms) != maxFormsPerPage {
		t.Fatalf("forms = %d, want cap %d", len(forms), maxFormsPerPage)
	}
	for _, f := range forms {
		if len(f.Fields) > 40 {
			t.Fatalf("form %d has %d fields", f.Index, len(f.Fields))
		}
	}
}

func TestFindFormsSkipsOversizedFormTag(t *testing.T) {
	big := "<form " + strings.Repeat("a=1 ", (maxFormTagBytes+1024)/4) + "></form>"
	normal := "<form><input name=a></form>"
	forms := findForms("/index.html", []byte(big+normal), func(string) bool { return false })
	if len(forms) != 1 || forms[0].Before != "<form>" {
		t.Fatalf("forms = %+v", forms)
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
	plan, err := f.p.PlanForms(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Forms) != maxFormsPerPlan {
		t.Fatalf("forms = %d, want %d", len(plan.Forms), maxFormsPerPlan)
	}
}

func TestHTMLScannersHandleUnclosedConstructs(t *testing.T) {
	units := []string{"<!--<b>", "<script>", "<style>", "<!--", "<a b"}
	for _, unit := range units {
		text := []byte(strings.Repeat(unit, (256<<10)/len(unit)))
		htmlPartRe.FindAllIndex(text, -1)
		pinnedFiles("/index.html", text)
	}
}

func TestFindImageRefsStopsAtBudget(t *testing.T) {
	src := []byte(strings.Repeat(`"a.png`, 3000))
	budget := 50
	dirBudget := 1_000_000
	refs := findImageRefsBounded(context.Background(), "/app.js", src, []string{"/"}, nil, &budget, &dirBudget)
	if budget != 0 || len(refs) != 50 {
		t.Fatalf("budget %d, refs %d; want 0 and 50", budget, len(refs))
	}
	dirs := make([]string, 100)
	for i := range dirs {
		dirs[i] = fmt.Sprintf("/d%d", i)
	}
	budget, dirBudget = maxImageMatchesPerScan, 1_000_000
	refs = findImageRefsBounded(context.Background(), "/app.js", src, dirs, func(string) bool { return false }, &budget, &dirBudget)
	if len(refs) != 0 || budget != maxImageMatchesPerScan-maxImageMatchesPerFile {
		t.Fatalf("missing targets: budget %d, refs %d", budget, len(refs))
	}
	budget, dirBudget = maxImageMatchesPerScan, 1_000_000
	refs = findImageRefsBounded(context.Background(), "/app.js", src, dirs, func(string) bool { return true }, &budget, &dirBudget)
	if len(refs) != 0 {
		t.Fatalf("a name meaning %d files was kept", len(dirs))
	}
}

func TestFindImageRefsCapsDirectoryWorkAndChecksCancellation(t *testing.T) {
	src := []byte(strings.Repeat(`"a.png`, 3000))
	dirs := make([]string, 200)
	for i := range dirs {
		dirs[i] = fmt.Sprintf("/d%d", i)
	}
	budget, dirBudget := maxImageMatchesPerScan, 500
	refs := findImageRefsBounded(context.Background(), "/app.js", src, dirs, func(string) bool { return false }, &budget, &dirBudget)
	if len(refs) != 0 || dirBudget != 0 || budget == maxImageMatchesPerScan-maxImageMatchesPerFile {
		t.Fatalf("directory budget: dirs %d, matches %d, refs %d", dirBudget, budget, len(refs))
	}
	ctx, cancel := context.WithCancel(context.Background())
	checks := 0
	budget, dirBudget = maxImageMatchesPerScan, 1_000_000
	refs = findImageRefsBounded(ctx, "/app.js", src, dirs, func(string) bool {
		checks++
		cancel()
		return false
	}, &budget, &dirBudget)
	if len(refs) != 0 || checks == 0 || checks > 100 {
		t.Fatalf("cancellation: checks %d, refs %d", checks, len(refs))
	}
}

func TestPlanImagesBoundsManyNamesAndDirectories(t *testing.T) {
	f := newFx(t)
	files := map[string]string{
		"index.html": "<h1>x</h1>",
		"a.js":       strings.Repeat(`"a.png`, (64<<10)/6) + `"`,
	}
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("d%d/x.html", i)] = "<h1>x</h1>"
	}
	s, _, err := f.p.Create(context.Background(), CreateInput{Name: "Images", Domain: "images.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(files)})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.p.PlanImages(context.Background(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 0 || len(plan.Images) != 0 {
		t.Fatalf("missing images were planned: %+v", plan)
	}
}
