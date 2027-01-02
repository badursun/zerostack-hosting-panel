package i18n

import (
	"path/filepath"
	"regexp"
	"slices"
	"testing"
)

// The start page of the help sends people to a task in a chapter. Both languages offer the same
// tasks in the same order, and each one is planned in the outline the chapters are written from.
func TestHelpStartPageMatchesTheOutline(t *testing.T) {
	root := filepath.Join("..", "..", "help")
	planned, chapter := map[string]bool{}, ""
	outline := regexp.MustCompile("(?m)^## .*\\(`([a-z-]+\\.md)`\\)$|^- `(#[a-z0-9-]+)` ")
	for _, m := range outline.FindAllStringSubmatch(string(readText(t, filepath.Join(root, "OUTLINE.md"))), -1) {
		if m[1] != "" {
			chapter = m[1]
		}
		planned[chapter+m[2]] = true
	}
	link := regexp.MustCompile(`(?m)^- \[[^\]]+\]\(([^)]+)\)`)
	var pages [][]string
	for _, lang := range []string{"en", "tr"} {
		var links []string
		for _, m := range link.FindAllStringSubmatch(string(readText(t, filepath.Join(root, lang, "index.md"))), -1) {
			links = append(links, m[1])
			if !planned[m[1]] {
				t.Errorf("%s/index.md: %s is not in the outline", lang, m[1])
			}
		}
		for target := range planned {
			if !slices.Contains(links, target) {
				t.Errorf("%s/index.md does not lead to %s", lang, target)
			}
		}
		pages = append(pages, links)
	}
	if len(pages[0]) == 0 || !slices.Equal(pages[0], pages[1]) {
		t.Errorf("the start pages differ: %q and %q", pages[0], pages[1])
	}
}
