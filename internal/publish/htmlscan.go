package publish

import "bytes"

// The scanners in this file replace the regular expressions that used to walk pages. Regular
// expressions over unclosed comments, scripts or tags could rescan the rest of a file for every
// occurrence; these passes visit each byte a bounded number of times and keep the byte offsets of
// what they find.

type htmlParts struct{}

var htmlPartRe htmlParts

// FindAllIndex returns the comments, script and style elements, and opening tags of text, in the
// order a page has them.
func (htmlParts) FindAllIndex(text []byte, n int) [][]int {
	if n == 0 {
		return nil
	}
	var out [][]int
	forEachHTMLPart(text, func(start, end int) bool {
		if n > 0 && len(out) >= n {
			return false
		}
		out = append(out, []int{start, end})
		return true
	})
	return out
}

func forEachHTMLPart(text []byte, yield func(start, end int) bool) {
	i := 0
	noCommentClose, noScriptClose, noStyleClose := false, false, false
	for i < len(text) {
		rel := bytes.IndexByte(text[i:], '<')
		if rel < 0 {
			return
		}
		pos := i + rel
		if pos+4 <= len(text) && text[pos+1] == '!' && text[pos+2] == '-' && text[pos+3] == '-' {
			if !noCommentClose {
				if end := bytes.Index(text[pos+4:], []byte("-->")); end >= 0 {
					e := pos + 4 + end + 3
					if !yield(pos, e) {
						return
					}
					i = e
					continue
				}
				noCommentClose = true
			}
			i = pos + 1
			continue
		}
		handled := false
		for _, el := range [...]struct {
			name   string
			closed *bool
		}{
			{"script", &noScriptClose},
			{"style", &noStyleClose},
		} {
			openEnd, ok := openTagEndFold(text, pos, el.name)
			if !ok {
				continue
			}
			if !*el.closed {
				if _, closeEnd, found := findCloseTagFold(text, openEnd, el.name); found {
					if !yield(pos, closeEnd) {
						return
					}
					i = closeEnd
					handled = true
					break
				}
				*el.closed = true
			}
			// An element without a closing tag falls back to its opening tag.
			if !yield(pos, openEnd) {
				return
			}
			i = openEnd
			handled = true
			break
		}
		if handled {
			continue
		}
		if pos+2 <= len(text) && isASCIIAlpha(text[pos+1]) {
			rel := bytes.IndexByte(text[pos+1:], '>')
			if rel < 0 {
				return
			}
			end := pos + 1 + rel + 1
			if !yield(pos, end) {
				return
			}
			i = end
			continue
		}
		i = pos + 1
	}
}

// FindAll returns the comments, script and style elements, and opening tags of text.
func (htmlParts) FindAll(text []byte, n int) [][]byte {
	idx := htmlPartRe.FindAllIndex(text, n)
	if len(idx) == 0 {
		return nil
	}
	out := make([][]byte, len(idx))
	for i, at := range idx {
		out[i] = text[at[0]:at[1]]
	}
	return out
}

// tagNameFold reports whether tag starts with <name followed by a word boundary.
func tagNameFold(tag []byte, lower string) bool {
	if len(tag) < 2+len(lower) || tag[0] != '<' || !hasPrefixFoldAt(tag, 1, lower) {
		return false
	}
	after := 1 + len(lower)
	return after >= len(tag) || !isWordByte(tag[after])
}

// hasWordFold reports whether text has lower as a whole word, case-insensitively.
func hasWordFold(text []byte, lower string) bool {
	if len(lower) == 0 || len(text) < len(lower) {
		return false
	}
	first := lower[0]
	for i := 0; i+len(lower) <= len(text); i++ {
		c := text[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != first || i > 0 && isWordByte(text[i-1]) {
			continue
		}
		end := i + len(lower)
		if end < len(text) && isWordByte(text[end]) {
			continue
		}
		if hasPrefixFoldAt(text, i, lower) {
			return true
		}
	}
	return false
}

// openTagEndFold returns the end of an opening tag named name at pos, when the name has a word
// boundary after it. ok is false when pos is not such an opening tag or has no closing '>'.
func openTagEndFold(text []byte, pos int, name string) (end int, ok bool) {
	if pos+1+len(name) > len(text) || !hasPrefixFoldAt(text, pos+1, name) {
		return 0, false
	}
	after := pos + 1 + len(name)
	if after < len(text) && isWordByte(text[after]) {
		return 0, false
	}
	rel := bytes.IndexByte(text[after:], '>')
	if rel < 0 {
		return 0, false
	}
	return after + rel + 1, true
}

// findCloseTagFold finds the next </name\s*> at or after from.
func findCloseTagFold(text []byte, from int, name string) (start, end int, ok bool) {
	i := from
	for i < len(text) {
		rel := bytes.IndexByte(text[i:], '<')
		if rel < 0 {
			return 0, 0, false
		}
		i += rel
		if i+2+len(name) <= len(text) && text[i+1] == '/' && hasPrefixFoldAt(text, i+2, name) {
			j := i + 2 + len(name)
			for j < len(text) && isRegexSpace(text[j]) {
				j++
			}
			if j < len(text) && text[j] == '>' {
				return i, j + 1, true
			}
		}
		i++
	}
	return 0, 0, false
}

// forEachCloseTagFold visits every </name\s*> in text.
func forEachCloseTagFold(text []byte, name string, yield func(start, end int) bool) {
	i := 0
	for i < len(text) {
		start, end, ok := findCloseTagFold(text, i, name)
		if !ok {
			return
		}
		if !yield(start, end) {
			return
		}
		i = end
	}
}

// forEachNamedOpenTagFold visits opening tags whose names are in names, with a word boundary after
// the name. Tags are returned as whole slices up to the first '>'.
func forEachNamedOpenTagFold(text []byte, names []string, yield func(start, end int) bool) {
	i := 0
	for i < len(text) {
		rel := bytes.IndexByte(text[i:], '<')
		if rel < 0 {
			return
		}
		pos := i + rel
		matched := ""
		for _, name := range names {
			if pos+1+len(name) > len(text) || !hasPrefixFoldAt(text, pos+1, name) {
				continue
			}
			after := pos + 1 + len(name)
			if after < len(text) && isWordByte(text[after]) {
				continue
			}
			matched = name
			break
		}
		if matched == "" {
			i = pos + 1
			continue
		}
		rel = bytes.IndexByte(text[pos+1:], '>')
		if rel < 0 {
			return
		}
		end := pos + 1 + rel + 1
		if !yield(pos, end) {
			return
		}
		i = end
	}
}

// imageNamePattern finds names that end like a JPEG or PNG, without quotes, spaces, commas or
// brackets. It matches the same runs as the former regular expression, without collecting every
// match at once.
type imageNamePattern struct{}

var imageNameRe imageNamePattern

func (imageNamePattern) ForEach(text []byte, fn func(start, end int) bool) bool {
	for i := 0; i < len(text); {
		for i < len(text) && isImageNameDelimiter(text[i]) {
			i++
		}
		if i >= len(text) {
			return true
		}
		start := i
		for i < len(text) && !isImageNameDelimiter(text[i]) {
			i++
		}
		if end, ok := imageNameAtRunEnd(text, start, i); ok {
			if !fn(start, end) {
				return false
			}
		}
	}
	return true
}

func (imageNamePattern) FindAllIndex(text []byte, n int) [][]int {
	if n == 0 {
		return nil
	}
	var out [][]int
	imageNameRe.ForEach(text, func(start, end int) bool {
		if n > 0 && len(out) >= n {
			return false
		}
		out = append(out, []int{start, end})
		return true
	})
	return out
}

func (imageNamePattern) FindAll(text []byte, n int) [][]byte {
	if n == 0 {
		return nil
	}
	var out [][]byte
	imageNameRe.ForEach(text, func(start, end int) bool {
		if n > 0 && len(out) >= n {
			return false
		}
		out = append(out, text[start:end])
		return true
	})
	return out
}

func imageNameAtRunEnd(text []byte, start, end int) (int, bool) {
	for dot := end - 4; dot > start; dot-- {
		if text[dot] != '.' {
			continue
		}
		if dot+4 <= end {
			if asciiEqualFold(text[dot+1:dot+4], "png") || asciiEqualFold(text[dot+1:dot+4], "jpg") {
				return dot + 4, true
			}
		}
		if dot+5 <= end && asciiEqualFold(text[dot+1:dot+5], "jpeg") {
			return dot + 5, true
		}
	}
	return 0, false
}

func isImageNameDelimiter(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\r', '\f', '"', '\'', '`', '(', ')', '<', '>', ',', '=', '?', '#', '\\':
		return true
	}
	return false
}

func asciiEqualFold(b []byte, lower string) bool {
	if len(b) != len(lower) {
		return false
	}
	for i := range b {
		c := b[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func hasPrefixFoldAt(text []byte, pos int, lower string) bool {
	if pos < 0 || pos+len(lower) > len(text) {
		return false
	}
	return asciiEqualFold(text[pos:pos+len(lower)], lower)
}

func containsFoldASCII(text []byte, lower string) bool {
	if len(lower) == 0 {
		return true
	}
	if len(text) < len(lower) {
		return false
	}
	first := lower[0]
	for i := 0; i+len(lower) <= len(text); i++ {
		c := text[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c == first && hasPrefixFoldAt(text, i, lower) {
			return true
		}
	}
	return false
}

func isASCIIAlpha(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

func isWordByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '_'
}

func isRegexSpace(c byte) bool {
	switch c {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	}
	return false
}
