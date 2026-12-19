package publish

import (
	"context"
	"testing"
)

func TestAnalysisTreatsKnownFormPathsAsServicePaths(t *testing.T) {
	f, ctx := newFx(t), context.Background()
	s, _, err := f.p.Create(ctx, CreateInput{Name: "Forms", Domain: "forms.example.com", ExpiresOn: "2030-01-01", ZipPath: f.zip(map[string]string{
		"index.html": `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Forms</title></head><body>
<form action="/_zerostack/form" method="post"><textarea name="message"></textarea></form>
<script src="/_zerostack/form-helper.js?v=1" defer></script>
<script src="/_zerostack/not-a-real-panel.js"></script>
<img src="/gone.png">
</body></html>`,
	})})
	if err != nil {
		t.Fatal(err)
	}
	hasMissing := func(a Analysis, target string) bool {
		for _, m := range a.MissingReferences {
			if m.From == "/index.html" && m.Target == target {
				return true
			}
		}
		return false
	}
	closed := func(a Analysis) map[string]bool {
		out := map[string]bool{}
		for _, m := range a.FormsDisabled {
			out[m.Path] = true
		}
		return out
	}

	// Forms are off for a new site: known form paths are not missing files, but the page uses
	// a form that visitors cannot send yet. Invented paths under the prefix stay findings.
	a, err := f.p.Analyze(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, known := range []string{"/_zerostack/form-helper.js?v=1", "/_zerostack/form"} {
		if hasMissing(a, known) {
			t.Errorf("known form path %q reported as missing: %+v", known, a.MissingReferences)
		}
	}
	for _, invented := range []string{"/_zerostack/not-a-real-panel.js", "/gone.png"} {
		if !hasMissing(a, invented) {
			t.Errorf("missing path %q not reported: %+v", invented, a.MissingReferences)
		}
	}
	if got := closed(a); !got["/_zerostack/form-helper.js"] || !got["/_zerostack/form"] || len(got) != 2 {
		t.Fatalf("forms disabled findings = %+v, want the helper and the form action", a.FormsDisabled)
	}

	// Once forms are on, the same paths are served by ZeroStack and neither finding remains.
	if _, err := f.d.W.ExecContext(ctx, `UPDATE sites SET forms_enabled = 1 WHERE id = ?`, s.ID); err != nil {
		t.Fatal(err)
	}
	a, err = f.p.Analyze(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.FormsDisabled) != 0 {
		t.Fatalf("forms disabled findings with forms on: %+v", a.FormsDisabled)
	}
	if hasMissing(a, "/_zerostack/form-helper.js?v=1") || hasMissing(a, "/_zerostack/form") {
		t.Fatalf("known form path reported as missing with forms on: %+v", a.MissingReferences)
	}
	if !hasMissing(a, "/_zerostack/not-a-real-panel.js") || !hasMissing(a, "/gone.png") {
		t.Fatalf("real missing paths lost with forms on: %+v", a.MissingReferences)
	}
}
