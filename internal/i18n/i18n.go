// Package i18n holds server-side message catalogs (public pages and e-mails).
// The panel UI has its own catalogs in web/src/locales; both use English as source and fallback.
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Source is the language every catalog is checked against and falls back to.
const Source = "en"

//go:embed catalogs/*.json
var files embed.FS

// Catalogs maps language tag → key → message.
type Catalogs map[string]map[string]string

// Load parses the embedded catalogs.
func Load() (Catalogs, error) { return load(files, "catalogs") }

func load(fsys fs.FS, dir string) (Catalogs, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}
	out := Catalogs{}
	for _, e := range entries {
		lang, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		b, err := fs.ReadFile(fsys, dir+"/"+e.Name())
		if err != nil {
			return nil, err
		}
		m := map[string]string{}
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, fmt.Errorf("catalog %s: %w", e.Name(), err)
		}
		out[lang] = m
	}
	if _, ok := out[Source]; !ok {
		return nil, fmt.Errorf("catalog %s.json missing", Source)
	}
	return out, nil
}

// Languages returns the available languages, source first.
func (c Catalogs) Languages() []string {
	langs := make([]string, 0, len(c))
	for l := range c {
		if l != Source {
			langs = append(langs, l)
		}
	}
	sort.Strings(langs)
	return append([]string{Source}, langs...)
}

// T returns the message for key in lang, falling back to the source language, then to the key.
func (c Catalogs) T(lang, key string) string {
	if m, ok := c[lang][key]; ok {
		return m
	}
	if m, ok := c[Source][key]; ok {
		return m
	}
	return key
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func placeholders(s string) []string {
	var out []string
	for _, m := range placeholder.FindAllStringSubmatch(s, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// Check reports missing keys, unknown keys and placeholder mismatches against the source.
func (c Catalogs) Check() []string {
	var problems []string
	src := c[Source]
	for _, lang := range c.Languages()[1:] {
		cat := c[lang]
		for k, v := range src {
			tv, ok := cat[k]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: missing %q", lang, k))
				continue
			}
			if !slices.Equal(placeholders(v), placeholders(tv)) {
				problems = append(problems, fmt.Sprintf("%s: %q placeholders differ from %s", lang, k, Source))
			}
		}
		for k := range cat {
			if _, ok := src[k]; !ok {
				problems = append(problems, fmt.Sprintf("%s: unknown key %q", lang, k))
			}
		}
	}
	sort.Strings(problems)
	return problems
}
