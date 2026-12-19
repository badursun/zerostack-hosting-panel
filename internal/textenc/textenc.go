// Package textenc finds the character encoding of static text files using the same rules a
// browser does: a byte order mark, then valid UTF-8, then what the file itself declares
// (HTML meta charset or http-equiv, CSS @charset, XML declaration). Names follow the WHATWG
// list through golang.org/x/net/html/charset; nothing is ever guessed from letter frequencies.
package textenc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/transform"
)

const prefixLimit = 4096

// Info is what Inspect found in one text file.
type Info struct {
	Charset   string `json:"charset,omitempty"`  // the header should name this (BOM, UTF-8, declaration)
	Declared  string `json:"declared,omitempty"` // canonical label from the file's own declaration
	ValidUTF8 bool   `json:"-"`                  // the bytes are valid UTF-8 (BOM absent)
}

var (
	ErrInvalidUTF8        = errors.New("not valid UTF-8")
	ErrUnsupportedCharset = errors.New("unsupported charset")
)

// UnrepresentableError means a character of the edited text does not exist in the file's
// encoding.
type UnrepresentableError struct {
	Charset string
	Rune    rune
}

func (e *UnrepresentableError) Error() string {
	return fmt.Sprintf("character %q cannot be saved in %s", e.Rune, e.Charset)
}

type textKind int

const (
	kindOther textKind = iota
	kindHTML
	kindCSS
	kindXML
)

func kindOf(p string) textKind {
	switch strings.ToLower(path.Ext(p)) {
	case ".html", ".htm":
		return kindHTML
	case ".css":
		return kindCSS
	case ".xml", ".svg":
		return kindXML
	}
	return kindOther
}

// Inspect reads path's content from r and finds its encoding. It consumes r as needed.
func Inspect(p string, r io.Reader) (Info, error) {
	buf := make([]byte, prefixLimit)
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Info{}, err
	}
	prefix := buf[:n]
	if label := bomLabel(prefix); label != "" {
		return Info{Charset: label, ValidUTF8: label == "utf-8"}, nil
	}
	ascii := &asciiReader{r: r, only: isASCII(prefix)}
	valid, err := validUTF8Stream(prefix, ascii)
	if err != nil {
		return Info{}, err
	}
	decl := DeclaredEncoding(p, prefix)
	if valid {
		// Plain ASCII is the same in almost every encoding, so here the file's own word counts: scripts
		// and styles without a name of their own take the encoding of the page, forms are sent in it,
		// and ISO-2022-JP looks like ASCII.
		if ascii.only && decl != "" && !strings.HasPrefix(decl, "utf-16") {
			return Info{Charset: decl, Declared: decl, ValidUTF8: true}, nil
		}
		return Info{Charset: "utf-8", Declared: decl, ValidUTF8: true}, nil
	}
	return Info{Charset: decl, Declared: decl, ValidUTF8: false}, nil
}

// InspectBytes is Inspect for bytes already in memory.
func InspectBytes(p string, data []byte) Info {
	info, err := Inspect(p, bytes.NewReader(data))
	if err != nil {
		return Info{}
	}
	return info
}

func isASCII(b []byte) bool {
	for _, c := range b {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// asciiReader notes whether everything that was read through it is ASCII.
type asciiReader struct {
	r    io.Reader
	only bool
}

func (a *asciiReader) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	a.only = a.only && isASCII(p[:n])
	return n, err
}

func validUTF8Stream(prefix []byte, r io.Reader) (bool, error) {
	var carry []byte
	check := func(chunk []byte, final bool) bool {
		data := chunk
		if len(carry) > 0 {
			data = append(append([]byte{}, carry...), chunk...)
			carry = nil
		}
		if final {
			return utf8.Valid(data)
		}
		cut := len(data)
		// A rune is at most 4 bytes: only the last 3 bytes can be an incomplete start.
		for i := len(data) - 1; i >= 0 && i >= len(data)-3; i-- {
			if utf8.RuneStart(data[i]) {
				if !utf8.FullRune(data[i:]) {
					cut = i
					carry = append(carry, data[i:]...)
				}
				break
			}
		}
		return utf8.Valid(data[:cut])
	}
	if !check(prefix, false) {
		return false, nil
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 && !check(buf[:n], false) {
			return false, nil
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false, err
		}
	}
	return check(nil, true), nil
}

func bomLabel(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return "utf-8"
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return "utf-16le"
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return "utf-16be"
	}
	return ""
}

func bomBytes(label string) []byte {
	switch label {
	case "utf-8":
		return []byte{0xEF, 0xBB, 0xBF}
	case "utf-16le":
		return []byte{0xFF, 0xFE}
	case "utf-16be":
		return []byte{0xFE, 0xFF}
	}
	return nil
}

// HasBOM reports whether data starts with the byte order mark of label.
func HasBOM(label string, data []byte) bool {
	bom := bomBytes(label)
	return len(bom) > 0 && bytes.HasPrefix(data, bom)
}

// PrependBOM adds label's byte order mark unless data already starts with it.
func PrependBOM(label string, data []byte) []byte {
	bom := bomBytes(label)
	if len(bom) == 0 || bytes.HasPrefix(data, bom) {
		return data
	}
	out := make([]byte, 0, len(bom)+len(data))
	out = append(out, bom...)
	out = append(out, data...)
	return out
}

// Canonical returns the WHATWG canonical name of label, or "" when it is not in the list.
func Canonical(label string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		return ""
	}
	if _, name := charset.Lookup(label); name != "" {
		return strings.ToLower(name)
	}
	return ""
}

var (
	charsetRe = regexp.MustCompile(`(?i)^\s*@charset\s+["']([^"']+)["']\s*;`)
	// As loosely as browsers read it: old pages write "charset = windows-1254" or leave out the semicolon.
	contentRe = regexp.MustCompile(`(?i)charset\s*=\s*["']?([^\s"';]+)`)
	xmlEncRe  = regexp.MustCompile(`(?i)^\s*<\?xml[^>]*\bencoding\s*=\s*["']([^"']+)["']`)
)

// DeclaredEncoding returns the canonical label the file declares in its own leading bytes,
// or "" when it says nothing (or names an encoding outside the WHATWG list).
func DeclaredEncoding(p string, prefix []byte) string {
	switch kindOf(p) {
	case kindHTML:
		return declaredHTML(prefix)
	case kindCSS:
		if m := charsetRe.FindSubmatch(prefix); m != nil {
			return Canonical(string(m[1]))
		}
	case kindXML:
		if m := xmlEncRe.FindSubmatch(prefix); m != nil {
			return Canonical(string(m[1]))
		}
	}
	return ""
}

func declaredHTML(prefix []byte) string {
	z := html.NewTokenizer(bytes.NewReader(prefix))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			if !strings.EqualFold(string(name), "meta") {
				continue
			}
			var cs, httpEquiv, content string
			for more := true; more; {
				k, v, m := z.TagAttr()
				more = m
				switch strings.ToLower(string(k)) {
				case "charset":
					cs = string(v)
				case "http-equiv":
					httpEquiv = string(v)
				case "content":
					content = string(v)
				}
			}
			if cs != "" {
				if label := Canonical(cs); label != "" {
					return label
				}
			}
			if strings.EqualFold(strings.TrimSpace(httpEquiv), "content-type") && content != "" {
				if m := contentRe.FindStringSubmatch(content); m != nil {
					if label := Canonical(m[1]); label != "" {
						return label
					}
				}
			}
		}
	}
}

// WithCharset adds a charset parameter to a base media type when label is not empty.
func WithCharset(base, label string) string {
	if label == "" {
		return base
	}
	return base + "; charset=" + label
}

// CharsetFromType returns the charset parameter of a stored Content-Type, canonicalized when
// it is known.
func CharsetFromType(contentType string) string {
	_, params, err := mime.ParseMediaType(contentType)
	if err == nil {
		if cs := params["charset"]; cs != "" {
			if label := Canonical(cs); label != "" {
				return label
			}
			return strings.ToLower(strings.TrimSpace(cs))
		}
		return ""
	}
	if i := strings.Index(strings.ToLower(contentType), "charset="); i >= 0 {
		cs := contentType[i+len("charset="):]
		if j := strings.IndexAny(cs, "; "); j >= 0 {
			cs = cs[:j]
		}
		cs = strings.Trim(cs, `"'`)
		if label := Canonical(cs); label != "" {
			return label
		}
		return strings.ToLower(strings.TrimSpace(cs))
	}
	return ""
}

// Decode converts bytes in label to UTF-8 text for the editor, removing a byte order mark.
func Decode(label string, data []byte) (string, error) {
	if label == "" || strings.EqualFold(label, "utf-8") {
		if !utf8.Valid(data) {
			return "", ErrInvalidUTF8
		}
		return strings.TrimPrefix(string(data), "\uFEFF"), nil
	}
	e, _ := charset.Lookup(label)
	if e == nil {
		return "", ErrUnsupportedCharset
	}
	out, _, err := transform.Bytes(e.NewDecoder(), data)
	if err != nil {
		return "", err
	}
	return strings.TrimPrefix(string(out), "\uFEFF"), nil
}

// Encode converts UTF-8 text to label. A character that does not exist in that encoding is
// refused with UnrepresentableError instead of being replaced or turned into an entity.
func Encode(label string, text string) ([]byte, error) {
	if label == "" || strings.EqualFold(label, "utf-8") {
		return []byte(text), nil
	}
	e, _ := charset.Lookup(label)
	if e == nil {
		return nil, ErrUnsupportedCharset
	}
	out, _, err := transform.Bytes(e.NewEncoder(), []byte(text))
	if err != nil {
		return nil, err
	}
	back, _, err := transform.Bytes(e.NewDecoder(), out)
	if err != nil || string(back) != text {
		return nil, &UnrepresentableError{Charset: strings.ToLower(label), Rune: firstDifferingRune(text, string(back))}
	}
	return out, nil
}

func firstDifferingRune(orig, got string) rune {
	or, gr := []rune(orig), []rune(got)
	for i, r := range or {
		if i >= len(gr) || gr[i] != r {
			return r
		}
	}
	if len(or) > 0 {
		return or[len(or)-1]
	}
	return utf8.RuneError
}
