package publish

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// FileKind is how much of a site is of one kind.
type FileKind struct {
	Kind     string `json:"kind"` // pages | styles | scripts | images | fonts | media | other
	Files    int    `json:"files"`
	Bytes    int64  `json:"bytes"`
	Transfer int64  `json:"transfer"` // compressed, as visitors get it
}

// PageWeight is a page with everything it names directly or through its styles.
type PageWeight struct {
	Path     string `json:"path"`
	Files    int    `json:"files"`
	Transfer int64  `json:"transfer"`
}

const maxPageWeights = 10

var (
	fileNameRe = regexp.MustCompile(`[^\s"'()<>,;=/\\?#&` + "`" + `]+\.[A-Za-z0-9]{1,8}`)
	// Files that are asked for by name without any page naming them.
	wellKnown = map[string]bool{"favicon.ico": true, "robots.txt": true, "sitemap.xml": true, "humans.txt": true, "ads.txt": true,
		"security.txt": true, "site.webmanifest": true, "manifest.json": true, "browserconfig.xml": true, "sw.js": true, "service-worker.js": true}
)

func fileKind(p, mime string) string {
	mime, _, _ = strings.Cut(mime, ";")
	switch {
	case mime == "text/html":
		return "pages"
	case mime == "text/css":
		return "styles"
	case strings.Contains(mime, "javascript"):
		return "scripts"
	case strings.HasPrefix(mime, "image/"):
		return "images"
	case strings.HasPrefix(mime, "font/") || slices.Contains([]string{".woff", ".woff2", ".ttf", ".otf", ".eot"}, strings.ToLower(path.Ext(p))):
		return "fonts"
	case strings.HasPrefix(mime, "video/") || strings.HasPrefix(mime, "audio/"):
		return "media"
	}
	return "other"
}

// fileMap collects, while the files are read, what there is and what names what.
type fileMap struct {
	kinds map[string]*FileKind
	names map[string]bool            // every file name that occurs in a text, lower case
	uses  map[string]map[string]bool // page or style → files it loads
}

func newFileMap() *fileMap {
	return &fileMap{kinds: map[string]*FileKind{}, names: map[string]bool{}, uses: map[string]map[string]bool{}}
}

func (m *fileMap) add(p string, e *content.Entry) {
	k := fileKind(p, e.Type)
	if m.kinds[k] == nil {
		m.kinds[k] = &FileKind{Kind: k}
	}
	m.kinds[k].Files++
	m.kinds[k].Bytes += e.Size
	m.kinds[k].Transfer += entryTransfer(e)
}

// addNames records file names that were seen in a text and are real site files.
func (m *fileMap) addNames(names []string) {
	for _, name := range names {
		m.names[name] = true
	}
}

func (m *fileMap) use(from, target string) {
	if m.uses[from] == nil {
		m.uses[from] = map[string]bool{}
	}
	m.uses[from][target] = true
}

func (m *fileMap) kindList() []FileKind {
	out := []FileKind{}
	for _, k := range m.kinds {
		out = append(out, *k)
	}
	slices.SortFunc(out, func(a, b FileKind) int {
		if a.Transfer != b.Transfer {
			return int(b.Transfer - a.Transfer)
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return out
}

// heaviest returns the pages with the most to download. Links to other pages do not count.
func (m *fileMap) heaviest(files map[string]*content.Entry) []PageWeight {
	out := []PageWeight{}
	for p, e := range files {
		if fileKind(p, e.Type) != "pages" {
			continue
		}
		w, seen := PageWeight{Path: p, Files: 1, Transfer: entryTransfer(e)}, map[string]bool{p: true}
		var add func(from string)
		add = func(from string) {
			for target := range m.uses[from] {
				t := files[target]
				if t == nil || seen[target] || fileKind(target, t.Type) == "pages" {
					continue
				}
				seen[target] = true
				w.Files++
				w.Transfer += entryTransfer(t)
				add(target)
			}
		}
		add(p)
		out = append(out, w)
	}
	slices.SortFunc(out, func(a, b PageWeight) int {
		if a.Transfer != b.Transfer {
			return int(b.Transfer - a.Transfer)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out[:min(len(out), maxPageWeights)]
}

// unnamed returns files whose name occurs nowhere in the site's texts. A script that puts names
// together may still load them, so this is a hint and no more.
func (m *fileMap) unnamed(files map[string]*content.Entry) []AssetRef {
	list := []AssetRef{}
	for _, p := range sortedPaths(files) {
		e, base := files[p], strings.ToLower(path.Base(p))
		if fileKind(p, e.Type) == "pages" || wellKnown[base] || strings.HasPrefix(p, "/.well-known/") || m.names[base] {
			continue
		}
		list = appendCapped(list, AssetRef{Path: p, Size: e.Size, Type: e.Type})
	}
	return list
}
