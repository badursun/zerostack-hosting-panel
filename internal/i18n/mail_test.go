package i18n

import (
	"io/fs"
	"strings"
	"testing"
)

func dirSet(t *testing.T, fsis fs.FS, dir string) map[string]bool {
	t.Helper()
	entries, err := fs.ReadDir(fsis, dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, e := range entries {
		out[e.Name()] = true
	}
	return out
}

func TestMailTemplateFilesMatchAcrossLanguages(t *testing.T) {
	fsys := MailFS()
	enTemplates := dirSet(t, fsys, Source)
	if len(enTemplates) == 0 {
		t.Fatal("no mail templates embedded")
	}
	for _, lang := range cachedCatalogs().Languages()[1:] {
		got := dirSet(t, fsys, lang)
		for name := range enTemplates {
			if !got[name] {
				t.Errorf("%s: missing template %q", lang, name)
			}
		}
		for name := range got {
			if !enTemplates[name] {
				t.Errorf("%s: unknown template %q", lang, name)
			}
		}
		for name := range enTemplates {
			wantFiles := dirSet(t, fsys, Source+"/"+name)
			gotFiles := dirSet(t, fsys, lang+"/"+name)
			for f := range wantFiles {
				if !gotFiles[f] {
					t.Errorf("%s/%s: missing %q", lang, name, f)
				}
			}
			for f := range gotFiles {
				if !wantFiles[f] {
					t.Errorf("%s/%s: unknown file %q", lang, name, f)
				}
			}
		}
	}
}

func TestFormatDateUsesCatalogMonths(t *testing.T) {
	if got := FormatDate("en", 2027, 1, 2); got != "2 January 2027" {
		t.Fatalf("en date: %q", got)
	}
	if got := FormatDate("tr", 2027, 12, 23); got != "23 Aralık 2027" {
		t.Fatalf("tr date: %q", got)
	}
	if got := FormatDate("xx", 2027, 1, 2); got != "2 January 2027" {
		t.Fatalf("fallback date: %q", got)
	}
}

func TestMailTemplateFilesAreNonEmpty(t *testing.T) {
	fsys := MailFS()
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		if strings.TrimSpace(string(b)) == "" {
			t.Errorf("empty template file %s", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
