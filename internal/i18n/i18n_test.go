package i18n

import (
	"testing"
	"testing/fstest"
)

func TestEmbeddedCatalogsAreComplete(t *testing.T) {
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if problems := c.Check(); len(problems) > 0 {
		t.Fatalf("catalog problems:\n%v", problems)
	}
	if got := c.T("en", "public.unavailable.title"); got != "Service Unavailable" {
		t.Fatalf("unexpected source text %q", got)
	}
}

func TestCheckFindsProblemsAndFallbackWorks(t *testing.T) {
	fsys := fstest.MapFS{
		"c/en.json": {Data: []byte(`{"a":"Hello {name}","b":"Bye"}`)},
		"c/xx.json": {Data: []byte(`{"a":"Hallo {nom}","c":"?"}`)},
	}
	c, err := load(fsys, "c")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(c.Check()); got != 3 { // placeholder mismatch, missing b, unknown c
		t.Fatalf("want 3 problems, got %d: %v", got, c.Check())
	}
	if c.T("xx", "b") != "Bye" || c.T("xx", "zzz") != "zzz" {
		t.Fatal("fallback broken")
	}
}
