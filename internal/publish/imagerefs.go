package publish

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"
)

// References to images are found and replaced as bytes: a page stays exactly as it was apart from the
// names. Only places a browser loads an image from are looked at. What cannot be recognized (a name a
// script puts together) keeps working, because the original files stay.

var (
	// A name that ends like a photo or drawing, without quotes, spaces, commas or brackets.
	imageNameRe = regexp.MustCompile("(?i)[^\\s\"'`()<>,=?#\\\\]+\\.(?:jpe?g|png)")
	// Comments, scripts, styles and tags, in the order in which a page has them.
	htmlPartRe  = regexp.MustCompile(`(?is)<!--.*?-->|<script\b[^>]*>.*?</script\s*>|<style\b[^>]*>.*?</style\s*>|<[a-z][^>]*>`)
	openTagRe   = regexp.MustCompile(`(?is)^<[a-z][^>]*>`)
	metaTagRe   = regexp.MustCompile(`(?i)^<(?:meta|base)\b`)
	linkTagRe   = regexp.MustCompile(`(?i)^<link\b`)
	iconRe      = regexp.MustCompile(`(?i)\bicon\b`)
	baseTagRe   = regexp.MustCompile(`(?i)<base\b[^>]*\bhref\s*=`)
	integrityRe = regexp.MustCompile(`(?i)\sintegrity\s*=`)
	addressRe   = regexp.MustCompile(`(?i)\s(?:src|href)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

type textKind int

const (
	kindNone textKind = iota
	kindHTML
	kindCSS
	kindJS
)

func textKindOf(p string) textKind {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return kindHTML
	case ".css":
		return kindCSS
	case ".js", ".mjs":
		return kindJS
	}
	return kindNone
}

// imageRef is one name in a text: text[start:end] without its query.
type imageRef struct {
	start, end int
	targets    []string // the site paths it may mean; several only in a script
}

// findImageRefs returns the image names in a file, in order. pageDirs are the directories of the
// site's pages, against which a browser resolves the names in a script.
func findImageRefs(file string, text []byte, pageDirs []string) []imageRef {
	dir := []string{path.Dir(file)}
	switch textKindOf(file) {
	case kindCSS:
		return quotedRefs(text, 0, dir)
	case kindJS:
		return quotedRefs(text, 0, pageDirs)
	case kindHTML:
	default:
		return nil
	}
	if baseTagRe.Match(text) {
		return nil // names mean something else here
	}
	var out []imageRef
	for _, at := range htmlPartRe.FindAllIndex(text, -1) {
		part := text[at[0]:at[1]]
		if bytes.HasPrefix(part, []byte("<!--")) || metaTagRe.Match(part) {
			// What other services read (og:image) stays a format all of them know.
			continue
		}
		open := openTagRe.Find(part)
		if linkTagRe.Match(open) && iconRe.Match(open) {
			continue
		}
		out = append(out, tagRefs(open, at[0], dir)...)
		if len(open) < len(part) {
			out = append(out, quotedRefs(part[len(open):], at[0]+len(open), dir)...)
		}
	}
	return out
}

// tagRefs: every name in a tag, which also covers srcset, data-src and style attributes.
func tagRefs(tag []byte, offset int, dirs []string) []imageRef {
	var out []imageRef
	for _, at := range imageNameRe.FindAllIndex(tag, -1) {
		if at[0] > 0 && at[1] < len(tag) && isAddress(tag, at[0], at[1]) {
			out = appendRef(out, tag, at, offset, dirs)
		}
	}
	return out
}

// quotedRefs: names that are a whole string or a url(), as in styles and scripts.
func quotedRefs(text []byte, offset int, dirs []string) []imageRef {
	var out []imageRef
	for _, at := range imageNameRe.FindAllIndex(text, -1) {
		if at[0] == 0 || at[1] >= len(text) || !bytes.ContainsRune(opens, rune(text[at[0]-1])) || !bytes.ContainsRune(closes, rune(text[at[1]])) {
			continue
		}
		out = appendRef(out, text, at, offset, dirs)
	}
	return out
}

var (
	opens     = []byte("\"'`(")
	closes    = []byte("\"'`)?#")
	blanks    = []byte(", \t\r\n")
	srcsetEnd = regexp.MustCompile(`(?i)srcset\s*=\s*$`)
)

// isAddress tells whether tag[start:end] is a whole address: between quotes, without quotes, or one of
// several in a srcset. "my photo.jpg" is not the file photo.jpg.
func isAddress(tag []byte, start, end int) bool {
	before, after := rune(tag[start-1]), rune(tag[end])
	if before == '=' {
		return after == '>' || after == '?' || after == '#' || bytes.ContainsRune(blanks, after)
	}
	if bytes.ContainsRune(opens, before) && bytes.ContainsRune(closes, after) {
		return true
	}
	quote := bytes.LastIndexAny(tag[:start], "\"'")
	if quote < 0 || !srcsetEnd.Match(tag[:quote]) {
		return false
	}
	return (bytes.ContainsRune(opens, before) || bytes.ContainsRune(blanks, before)) &&
		(bytes.ContainsRune(closes, after) || bytes.ContainsRune(blanks, after))
}

func appendRef(out []imageRef, text []byte, at []int, offset int, dirs []string) []imageRef {
	name := string(text[at[0]:at[1]])
	var targets []string
	for _, dir := range dirs {
		if target, ok := resolveReference(path.Join(dir, "x"), name); ok && !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	if len(targets) == 0 {
		return out
	}
	return append(out, imageRef{start: offset + at[0], end: offset + at[1], targets: targets})
}

// replaceImageRefs writes the new names. exists tells whether a path is a file of the site: a name in
// a script that may mean several files is only changed when all of them were converted.
func replaceImageRefs(text []byte, refs []imageRef, converted map[string]string, exists func(string) bool) ([]byte, int) {
	var out bytes.Buffer
	last, count := 0, 0
	for _, ref := range refs {
		ending, same := "", true
		for _, target := range ref.targets {
			to, ok := converted[target]
			switch {
			case ok:
				e := to[len(target)-len(path.Ext(target)):]
				same = same && (ending == "" || ending == e)
				ending = e
			case exists(target):
				same = false
			}
		}
		if ending == "" || !same {
			continue
		}
		name := text[ref.start:ref.end]
		out.Write(text[last:ref.start])
		out.Write(name[:len(name)-len(path.Ext(string(name)))])
		out.WriteString(ending)
		last = ref.end
		count++
	}
	if count == 0 {
		return text, 0
	}
	out.Write(text[last:])
	return out.Bytes(), count
}

// pinnedFiles are the scripts and styles a page names with a checksum. Changing one would make
// browsers refuse it.
func pinnedFiles(file string, html []byte) []string {
	var out []string
	for _, tag := range htmlPartRe.FindAll(html, -1) {
		open := openTagRe.Find(tag)
		if !integrityRe.Match(open) {
			continue
		}
		for _, m := range addressRe.FindAllSubmatch(open, -1) {
			if target, ok := resolveReference(file, string(firstNonNil(m[1], m[2], m[3]))); ok {
				out = append(out, target)
			}
		}
	}
	return out
}
