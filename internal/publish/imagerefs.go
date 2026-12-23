package publish

import (
	"bytes"
	"context"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
)

// References to images are found and replaced as bytes: a page stays exactly as it was apart from the
// names. Only places a browser loads an image from are looked at. What cannot be recognized (a name a
// script puts together) keeps working, because the original files stay.

const (
	// Bounds on one scan: a page can name the same picture very many times, and a script can mean
	// the same name in every page directory. Past these limits the original names stay untouched.
	maxImageMatchesPerFile = 2000
	maxImageMatchesPerScan = 10000
	maxImageTargetsPerRef  = 64
	maxImageDirChecks      = 2_000_000
)

var (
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
	budget := maxImageMatchesPerFile
	dirBudget := maxImageDirChecks
	return findImageRefsBounded(context.Background(), file, text, pageDirs, nil, &budget, &dirBudget)
}

// findImageRefsBounded finds names in a file, filtering targets with exists when it is not nil.
// budget is the number of name matches that may still be examined in the whole scan.
func findImageRefsBounded(ctx context.Context, file string, text []byte, pageDirs []string, exists func(string) bool, budget, dirBudget *int) []imageRef {
	if *budget <= 0 || *dirBudget <= 0 || ctx.Err() != nil {
		return nil
	}
	limit := min(*budget, maxImageMatchesPerFile)
	used := 0
	defer func() { *budget -= used }()
	dir := []string{path.Dir(file)}
	switch textKindOf(file) {
	case kindCSS:
		return quotedRefsBudget(ctx, text, 0, dir, exists, &limit, &used, dirBudget)
	case kindJS:
		return quotedRefsBudget(ctx, text, 0, pageDirs, exists, &limit, &used, dirBudget)
	case kindHTML:
	default:
		return nil
	}
	if hasBaseHref(text) {
		return nil // names mean something else here
	}
	var out []imageRef
	forEachHTMLPart(text, func(start, end int) bool {
		if limit <= 0 || *dirBudget <= 0 || ctx.Err() != nil {
			return false
		}
		part := text[start:end]
		if bytes.HasPrefix(part, []byte("<!--")) || isMetaOrBaseTag(part) {
			// What other services read (og:image) stays a format all of them know.
			return true
		}
		open := openingTag(part)
		if isLinkIconTag(open) {
			return true
		}
		out = append(out, tagRefsBudget(ctx, open, start, dir, exists, &limit, &used, dirBudget)...)
		if len(open) < len(part) && limit > 0 {
			out = append(out, quotedRefsBudget(ctx, part[len(open):], start+len(open), dir, exists, &limit, &used, dirBudget)...)
		}
		return true
	})
	return out
}

// openingTag returns the opening tag at the start of part, through its first '>'.
func openingTag(part []byte) []byte {
	if len(part) < 2 || part[0] != '<' || !isASCIIAlpha(part[1]) {
		return nil
	}
	if end := bytes.IndexByte(part, '>'); end >= 0 {
		return part[:end+1]
	}
	return nil
}

func isMetaOrBaseTag(part []byte) bool {
	return tagNameFold(part, "meta") || tagNameFold(part, "base")
}

func isLinkIconTag(open []byte) bool {
	return tagNameFold(open, "link") && hasWordFold(open, "icon")
}

// hasBaseHref reports whether the page has a <base> tag that names an href. The scan is linear,
// including when several '<base' prefixes appear before the next '>'.
func hasBaseHref(text []byte) bool {
	const name = "base"
	for i := 0; i < len(text); {
		rel := bytes.IndexByte(text[i:], '<')
		if rel < 0 {
			return false
		}
		pos := i + rel
		if pos+1+len(name) <= len(text) && hasPrefixFoldAt(text, pos+1, name) &&
			(pos+1+len(name) >= len(text) || !isWordByte(text[pos+1+len(name)])) {
			j := pos + 1 + len(name)
			for j < len(text) && text[j] != '>' {
				if j+4 <= len(text) && hasPrefixFoldAt(text, j, "href") &&
					(j == 0 || !isWordByte(text[j-1])) {
					k := j + 4
					for k < len(text) && isRegexSpace(text[k]) {
						k++
					}
					if k < len(text) && text[k] == '=' {
						return true
					}
				}
				j++
			}
			if j < len(text) {
				i = j + 1
				continue
			}
			return false
		}
		i = pos + 1
	}
	return false
}

func tagRefsBudget(ctx context.Context, tag []byte, offset int, dirs []string, exists func(string) bool, limit, used, dirBudget *int) []imageRef {
	var out []imageRef
	if tag == nil {
		return nil
	}
	imageNameRe.ForEach(tag, func(start, end int) bool {
		if *limit <= 0 || *dirBudget <= 0 || ctx.Err() != nil {
			return false
		}
		*limit--
		*used++
		if start > 0 && end < len(tag) && isAddress(tag, start, end) {
			out = appendRef(ctx, out, tag, start, end, offset, dirs, exists, dirBudget)
		}
		return *limit > 0 && *dirBudget > 0
	})
	return out
}

func quotedRefsBudget(ctx context.Context, text []byte, offset int, dirs []string, exists func(string) bool, limit, used, dirBudget *int) []imageRef {
	var out []imageRef
	imageNameRe.ForEach(text, func(start, end int) bool {
		if *limit <= 0 || *dirBudget <= 0 || ctx.Err() != nil {
			return false
		}
		*limit--
		*used++
		if start > 0 && end < len(text) && bytes.ContainsRune(opens, rune(text[start-1])) && bytes.ContainsRune(closes, rune(text[end])) {
			out = appendRef(ctx, out, text, start, end, offset, dirs, exists, dirBudget)
		}
		return *limit > 0 && *dirBudget > 0
	})
	return out
}

var (
	opens  = []byte("\"'`(")
	closes = []byte("\"'`)?#")
	blanks = []byte(", \t\r\n")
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
	if quote < 0 || !endsWithSrcsetEq(tag[:quote]) {
		return false
	}
	return (bytes.ContainsRune(opens, before) || bytes.ContainsRune(blanks, before)) &&
		(bytes.ContainsRune(closes, after) || bytes.ContainsRune(blanks, after))
}

// endsWithSrcsetEq matches (?i)srcset\s*=\s*$ without rescanning a whole tag for every name.
func endsWithSrcsetEq(b []byte) bool {
	j := len(b)
	for j > 0 && isRegexSpace(b[j-1]) {
		j--
	}
	if j == 0 || b[j-1] != '=' {
		return false
	}
	j--
	for j > 0 && isRegexSpace(b[j-1]) {
		j--
	}
	if j < len("srcset") || !hasPrefixFoldAt(b, j-len("srcset"), "srcset") {
		return false
	}
	// The expression has no word boundary before srcset, so any prefix is allowed.
	return true
}

type preparedImageName struct {
	ref      string
	abstract bool
	ok       bool
}

// prepareImageName performs the per-name part of resolveReference once, before trying page
// directories for a script reference.
func prepareImageName(name string) preparedImageName {
	ref := strings.TrimSpace(name)
	if ref == "" || strings.HasPrefix(ref, "#") {
		return preparedImageName{}
	}
	lower := strings.ToLower(ref)
	if strings.HasPrefix(lower, "//") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "mailto:") ||
		strings.HasPrefix(lower, "tel:") || strings.HasPrefix(lower, "javascript:") {
		return preparedImageName{}
	}
	if strings.Contains(ref, ":") {
		return preparedImageName{}
	}
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		ref = ref[:i]
	}
	if ref == "" {
		return preparedImageName{}
	}
	if dec, err := url.PathUnescape(ref); err == nil {
		ref = dec
	}
	if strings.Contains(ref, "\\") || strings.ContainsRune(ref, 0) {
		return preparedImageName{}
	}
	return preparedImageName{ref: ref, abstract: strings.HasPrefix(ref, "/"), ok: true}
}

func (n preparedImageName) resolve(dir string) (string, bool) {
	var full string
	if n.abstract {
		full = path.Clean(n.ref)
	} else {
		full = path.Clean(path.Join(dir, n.ref))
	}
	if !strings.HasPrefix(full, "/") || strings.Contains(full, "..") {
		return "", false
	}
	if full == "/" || strings.HasSuffix(n.ref, "/") {
		if !strings.HasSuffix(full, "/") {
			full += "/"
		}
		full += "index.html"
	}
	return full, true
}

func appendRef(ctx context.Context, out []imageRef, text []byte, start, end, offset int, dirs []string, exists func(string) bool, dirBudget *int) []imageRef {
	if len(dirs) == 0 {
		return out
	}
	prepared := prepareImageName(string(text[start:end]))
	if !prepared.ok {
		return out
	}
	var targets []string
	check := func(dir string) bool {
		if *dirBudget <= 0 {
			return false
		}
		*dirBudget--
		target, ok := prepared.resolve(dir)
		if !ok || slices.Contains(targets, target) {
			return true
		}
		if exists != nil && !exists(target) {
			return true
		}
		if len(targets) == maxImageTargetsPerRef {
			// A name that means too many files is left as written.
			return false
		}
		targets = append(targets, target)
		return true
	}
	if prepared.abstract {
		if ctx.Err() != nil || !check("") {
			return out
		}
	} else {
		for i, dir := range dirs {
			if i%64 == 0 && ctx.Err() != nil {
				return out
			}
			if !check(dir) {
				return out
			}
		}
	}
	if len(targets) == 0 {
		return out
	}
	return append(out, imageRef{start: offset + start, end: offset + end, targets: targets})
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
	forEachHTMLPart(html, func(start, end int) bool {
		open := openingTag(html[start:end])
		if open == nil || !integrityRe.Match(open) {
			return true
		}
		for _, m := range addressRe.FindAllSubmatch(open, -1) {
			if target, ok := resolveReference(file, string(firstNonNil(m[1], m[2], m[3]))); ok {
				out = append(out, target)
			}
		}
		return true
	})
	return out
}
