package main

import (
	"bytes"
	"html"
	"mime"
	"net/url"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/transform"
)

var (
	metaCharsetRe = regexp.MustCompile(`(?is)<meta[^>]+charset\s*=\s*["']?\s*([a-z0-9_.:-]+)`)
	charsetRuleRe = regexp.MustCompile(`(?is)^@charset\s+"([^"]+)"`)
	ogURLRe       = regexp.MustCompile(`(?is)\bproperty\s*=\s*["']?og:url\b`)
	baseHrefRe    = regexp.MustCompile(`(?is)<base\b[^>]*\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// detectEncoding reads the charset from the Content-Type header, the BOM, the HTML meta
// tag, or the CSS @charset rule. HTML without one falls back to Windows-1252 as browsers do;
// other text without one is UTF-8.
func detectEncoding(contentType string, body []byte) encoding.Encoding {
	name := ""
	mediaType := ""
	if mt, params, err := mime.ParseMediaType(contentType); err == nil {
		mediaType = strings.ToLower(mt)
		name = params["charset"]
	}
	if name == "" && len(body) >= 3 && body[0] == 0xEF && body[1] == 0xBB && body[2] == 0xBF {
		name = "utf-8"
	}
	if name == "" && (mediaType == "" || mediaType == "text/html" || mediaType == "application/xhtml+xml") {
		head := body
		if len(head) > 4096 {
			head = head[:4096]
		}
		if m := metaCharsetRe.FindSubmatch(head); len(m) > 1 {
			name = string(m[1])
		}
	}
	if name == "" && strings.Contains(mediaType, "css") {
		head := body
		if len(head) > 256 {
			head = head[:256]
		}
		if m := charsetRuleRe.FindSubmatch(head); len(m) > 1 {
			name = string(m[1])
		}
	}
	if name == "" {
		if mediaType == "" || mediaType == "text/html" || mediaType == "application/xhtml+xml" {
			name = "windows-1252"
		} else {
			name = "utf-8"
		}
	}
	enc, err := htmlindex.Get(strings.TrimSpace(name))
	if err != nil {
		return nil
	}
	return enc
}

func decodeAttr(enc encoding.Encoding, raw []byte) string {
	if enc == nil {
		return string(raw)
	}
	out, _, err := transform.Bytes(enc.NewDecoder(), raw)
	if err != nil {
		return string(raw)
	}
	return string(out)
}

type formField struct {
	Name string `json:"name"`
	Type string `json:"type,omitempty"`
}

type formInfo struct {
	Action string      `json:"action"`
	Method string      `json:"method"`
	Fields []formField `json:"fields"`
}

type htmlScan struct {
	links []string // absolute URLs from <a href> and <area href>
	forms []formInfo
}

type pageRefSink interface {
	// local returns the output path for a same-site URL, if the crawler saved it.
	local(u *url.URL) (string, bool)
	// address returns a page's root-relative address ("/about", "/haber/x/"), or "" for a file
	// that is linked by its relative path.
	address(file string) string
	external(u *url.URL)
	unresolved(u *url.URL)
}

type scopedURL struct {
	u      *url.URL
	base   *url.URL
	from   string
	sink   pageRefSink
	scope  scope
	getEnc func() encoding.Encoding
}

func (s *scopedURL) rewrite(raw string, attr string) (string, bool) {
	if s.sink == nil {
		return "", false
	}
	decoded := strings.TrimSpace(html.UnescapeString(raw))
	low := strings.ToLower(decoded)
	if decoded == "" || strings.HasPrefix(decoded, "#") || strings.HasPrefix(low, "javascript:") ||
		strings.HasPrefix(low, "mailto:") || strings.HasPrefix(low, "tel:") || strings.HasPrefix(low, "data:") ||
		strings.HasPrefix(low, "blob:") || strings.HasPrefix(low, "about:") {
		return "", false
	}
	ref, err := url.Parse(decoded)
	if err != nil {
		return "", false
	}
	abs := s.base.ResolveReference(ref)
	if abs.Scheme != "http" && abs.Scheme != "https" {
		return "", false
	}
	if !s.scope.allows(abs) {
		s.sink.external(abs)
		return "", false
	}
	target, ok := s.sink.local(abs)
	if !ok {
		s.sink.unresolved(abs)
		return "", false
	}
	rel := s.sink.address(target)
	if rel == "" {
		rel = relativePath(s.from, target)
	}
	if ref.Fragment != "" || strings.HasSuffix(decoded, "#") {
		rel += "#" + ref.EscapedFragment()
	}
	return rel, true
}

func escapeAttrValue(v string, quote byte) string {
	v = strings.ReplaceAll(v, "&", "&amp;")
	if quote == '"' {
		v = strings.ReplaceAll(v, `"`, "&quot;")
	} else if quote == '\'' {
		v = strings.ReplaceAll(v, "'", "&#39;")
	}
	return v
}

func isLazyAttr(name string) bool {
	switch name {
	case "data-src", "data-lazy-src", "data-original", "data-url", "data-background", "data-bg":
		return true
	}
	return false
}

func isURLAttr(tag, attr string) bool {
	switch attr {
	case "href":
		return true
	case "src", "poster", "data":
		return true
	}
	return false
}

func findBase(doc []byte, pageURL *url.URL, enc encoding.Encoding) *url.URL {
	m := baseHrefRe.FindSubmatch(doc)
	if len(m) == 0 {
		return pageURL
	}
	var raw []byte
	for _, g := range m[1:] {
		if len(g) > 0 {
			raw = g
			break
		}
	}
	val := strings.TrimSpace(html.UnescapeString(decodeAttr(enc, raw)))
	ref, err := url.Parse(val)
	if err != nil || val == "" {
		return pageURL
	}
	resolved := pageURL.ResolveReference(ref)
	if resolved.User != nil {
		return pageURL
	}
	return resolved
}

// scanHTML walks raw HTML bytes, preserving every byte except rewritten URL attribute values.
// It also collects same-site page links and form descriptions for the crawler/report.
func scanHTML(doc []byte, pageURL *url.URL, from string, enc encoding.Encoding, base *url.URL, sink pageRefSink, collect *htmlScan) ([]byte, error) {
	if base == nil {
		base = pageURL
	}
	if sink == nil && collect == nil {
		return doc, nil
	}
	su := &scopedURL{base: base, from: from, sink: sink, scope: newScope(pageURL)}
	var out bytes.Buffer
	if sink != nil {
		out.Grow(len(doc))
	}
	write := func(b []byte) {
		if sink != nil {
			out.Write(b)
		}
	}
	var form *formInfo
	formDepth := 0
	flushForm := func() {
		if form != nil {
			if form.Action == "" {
				form.Action = pageURL.String()
			}
			if form.Method == "" {
				form.Method = "GET"
			}
			if collect != nil {
				collect.forms = append(collect.forms, *form)
			}
			form = nil
		}
	}

	i := 0
	for i < len(doc) {
		lt := bytes.IndexByte(doc[i:], '<')
		if lt < 0 {
			write(doc[i:])
			break
		}
		lt += i
		write(doc[i:lt])
		i = lt
		if i+1 >= len(doc) {
			write(doc[i:])
			break
		}
		next := doc[i+1]
		if next == '!' {
			if bytes.HasPrefix(doc[i:], []byte("<!--")) {
				end := bytes.Index(doc[i+4:], []byte("-->"))
				if end < 0 {
					write(doc[i:])
					break
				}
				end = i + 4 + end + 3
				write(doc[i:end])
				i = end
				continue
			}
			end := bytes.IndexByte(doc[i:], '>')
			if end < 0 {
				write(doc[i:])
				break
			}
			write(doc[i : i+end+1])
			i += end + 1
			continue
		}
		if next == '?' {
			end := bytes.IndexByte(doc[i:], '>')
			if end < 0 {
				write(doc[i:])
				break
			}
			write(doc[i : i+end+1])
			i += end + 1
			continue
		}
		if next == '/' {
			// End tag.
			j := i + 2
			for j < len(doc) && isTagNameByte(doc[j]) {
				j++
			}
			name := strings.ToLower(string(doc[i+2 : j]))
			gt := bytes.IndexByte(doc[j:], '>')
			if gt < 0 {
				write(doc[i:])
				break
			}
			end := j + gt + 1
			write(doc[i:end])
			if name == "form" && form != nil {
				if formDepth > 0 {
					formDepth--
				}
				if formDepth == 0 {
					flushForm()
				}
			}
			i = end
			continue
		}
		// Start tag.
		nameStart := i + 1
		j := nameStart
		for j < len(doc) && isTagNameByte(doc[j]) {
			j++
		}
		if j == nameStart {
			write(doc[i : i+1])
			i++
			continue
		}
		tag := strings.ToLower(string(doc[nameStart:j]))
		ogURL := false
		// Find the tag end, respecting quoted attributes.
		attrStart := j
		quote := byte(0)
		for ; j < len(doc); j++ {
			c := doc[j]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == '>' {
				break
			}
		}
		if j >= len(doc) {
			write(doc[i:])
			break
		}
		tagEnd := j + 1
		if tag == "meta" {
			ogURL = ogURLRe.Match(doc[i:tagEnd])
		}
		// Rebuild the tag into a scratch buffer only if something is rewritten.
		var tagBuf bytes.Buffer
		changed := false
		copyFrom := i
		emit := func(b []byte) {
			if changed {
				tagBuf.Write(b)
			}
		}
		// Attr parsing with byte offsets in doc[attrStart:tagEnd-1].
		p := attrStart
		limit := tagEnd - 1
		// Trim a self-closing slash for attribute scanning.
		if limit > p && doc[limit-1] == '/' {
			limit--
		}
		copyRange := func(a, b int) {
			if b <= a {
				return
			}
			if !changed {
				tagBuf.Write(doc[copyFrom:a])
				changed = true
				copyFrom = a
			}
			emit(doc[a:b])
		}
		// Re-scan attrs to rewrite values; we rewind history when changed first happens.
		for p < limit {
			for p < limit && isSpace(doc[p]) {
				p++
			}
			if p >= limit {
				break
			}
			ns := p
			for p < limit && !isSpace(doc[p]) && doc[p] != '=' && doc[p] != '>' {
				p++
			}
			if p == ns {
				p++
				continue
			}
			attrName := strings.ToLower(string(doc[ns:p]))
			for p < limit && isSpace(doc[p]) {
				p++
			}
			if p >= limit || doc[p] != '=' {
				if tag == "input" || tag == "select" || tag == "textarea" {
					_ = ns
				}
				continue
			}
			p++
			for p < limit && isSpace(doc[p]) {
				p++
			}
			if p >= limit {
				break
			}
			var vStart, vEnd int
			var q byte
			if doc[p] == '"' || doc[p] == '\'' {
				q = doc[p]
				vStart = p + 1
				e := bytes.IndexByte(doc[vStart:limit], q)
				if e < 0 {
					vEnd = limit
					p = limit
				} else {
					vEnd = vStart + e
					p = vEnd + 1
				}
			} else {
				vStart = p
				for p < limit && !isSpace(doc[p]) && doc[p] != '>' {
					p++
				}
				vEnd = p
			}
			rawValue := doc[vStart:vEnd]
			decoded := html.UnescapeString(decodeAttr(enc, rawValue))

			replacement := ""
			replace := false
			switch {
			case tag == "base" && attrName == "href":
				if sink != nil && decoded != "" {
					replacement = "./"
					replace = true
				}
			case tag == "form" && attrName == "action":
				if collect != nil {
					if form == nil {
						form = &formInfo{}
					}
					ref, err := url.Parse(strings.TrimSpace(decoded))
					if err == nil {
						form.Action = base.ResolveReference(ref).String()
					}
				}
			case tag == "form" && attrName == "method":
				if collect != nil {
					if form == nil {
						form = &formInfo{}
					}
					form.Method = strings.ToUpper(strings.TrimSpace(decoded))
				}
			case (tag == "input" || tag == "select" || tag == "textarea") && attrName == "name":
				if collect != nil && form != nil && strings.TrimSpace(decoded) != "" {
					typ := "text"
					if tag == "select" {
						typ = "select"
					} else if tag == "textarea" {
						typ = "textarea"
					}
					form.Fields = append(form.Fields, formField{Name: strings.TrimSpace(decoded), Type: typ})
				}
			case (tag == "input" || tag == "button") && attrName == "type":
				if collect != nil && form != nil && len(form.Fields) > 0 && tag == "input" {
					form.Fields[len(form.Fields)-1].Type = strings.TrimSpace(decoded)
				}
			case attrName == "srcset" || attrName == "data-srcset":
				if sink != nil {
					if v, ok := rewriteSrcset(su, rawValue, enc); ok {
						replacement, replace = v, true
					}
				}
			case attrName == "style":
				if sink != nil {
					if rewritten, ok := rewriteCSSBytes(rawValue, su); ok {
						replacement, replace = rewritten, true
					}
				}
			case attrName == "action" && tag == "form":
				// handled above
			case ogURL && attrName == "content":
				// og:url must stay absolute: the page's new address on the site's host.
				if sink != nil {
					if v, ok := su.rewrite(decoded, attrName); ok && strings.HasPrefix(v, "/") {
						replacement, replace = pageURL.Scheme+"://"+pageURL.Host+v, true
					}
				}
			case isURLAttr(tag, attrName) || isLazyAttr(attrName):
				if attrName == "href" && (tag == "a" || tag == "area") && collect != nil {
					ref, err := url.Parse(strings.TrimSpace(decoded))
					if err == nil {
						abs := base.ResolveReference(ref)
						if abs.Scheme == "http" || abs.Scheme == "https" {
							collect.links = append(collect.links, abs.String())
						}
					}
				}
				if sink != nil {
					if v, ok := su.rewrite(decoded, attrName); ok {
						replacement, replace = v, true
					}
				}
			}
			if replace {
				copyRange(copyFrom, vStart)
				if q != 0 {
					tagBuf.WriteString(escapeAttrValue(replacement, q))
				} else {
					tagBuf.WriteString(escapeAttrValue(replacement, '"'))
				}
				copyFrom = vEnd
			}
		}
		if changed {
			tagBuf.Write(doc[copyFrom:tagEnd])
			out.Write(tagBuf.Bytes())
		} else {
			out.Write(doc[i:tagEnd])
		}
		i = tagEnd
		if tag == "form" {
			if form == nil {
				form = &formInfo{}
			}
			formDepth++
		}
		if tag == "script" || tag == "style" || tag == "textarea" || tag == "title" {
			closeTag := []byte("</" + tag)
			ci := indexFold(doc[i:], closeTag)
			if ci < 0 {
				write(doc[i:])
				break
			}
			contentEnd := i + ci
			if tag == "style" && sink != nil {
				if rewritten, ok := rewriteCSSBytes(doc[i:contentEnd], su); ok {
					out.WriteString(rewritten)
				} else {
					out.Write(doc[i:contentEnd])
				}
			} else {
				write(doc[i:contentEnd])
			}
			// End tag itself is handled by the main loop; let it copy the closing tag.
			i = contentEnd
		}
	}
	if form != nil {
		flushForm()
	}
	if sink != nil {
		return out.Bytes(), nil
	}
	return nil, nil
}

func isTagNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == ':' || c == '_'
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func indexFold(haystack, needle []byte) int {
	if len(needle) == 0 {
		return 0
	}
	lowerNeedle := bytes.ToLower(needle)
	for i := 0; i+len(lowerNeedle) <= len(haystack); i++ {
		if bytes.EqualFold(haystack[i:i+len(lowerNeedle)], lowerNeedle) {
			return i
		}
	}
	return -1
}

func rewriteSrcset(su *scopedURL, raw []byte, enc encoding.Encoding) (string, bool) {
	decoded := html.UnescapeString(decodeAttr(enc, raw))
	parts := strings.Split(decoded, ",")
	changed := false
	for i, part := range parts {
		trim := strings.TrimSpace(part)
		if trim == "" || strings.HasPrefix(strings.ToLower(trim), "data:") {
			continue
		}
		fields := strings.Fields(trim)
		if len(fields) == 0 {
			continue
		}
		if repl, ok := su.rewrite(fields[0], "srcset"); ok {
			fields[0] = repl
			parts[i] = strings.Join(fields, " ")
			changed = true
		}
	}
	if !changed {
		return "", false
	}
	return strings.Join(parts, ", "), true
}

// rewriteCSSBytes rewrites url(...) and @import references inside a CSS fragment (a file,
// a <style> block or a style attribute). The rest of the bytes are left unchanged.
func rewriteCSSBytes(css []byte, su *scopedURL) (string, bool) {
	var out bytes.Buffer
	changed := false
	i := 0
	for i < len(css) {
		// Comments are copied as they are.
		if i+1 < len(css) && css[i] == '/' && css[i+1] == '*' {
			end := bytes.Index(css[i+2:], []byte("*/"))
			if end < 0 {
				out.Write(css[i:])
				break
			}
			end = i + 2 + end + 2
			out.Write(css[i:end])
			i = end
			continue
		}
		if isIdentStart(css[i]) && hasFoldPrefix(css[i:], "url(") {
			// Find the value inside url(...), respecting quotes.
			p := i + 4
			for p < len(css) && isSpace(css[p]) {
				p++
			}
			var q byte
			if p < len(css) && (css[p] == '"' || css[p] == '\'') {
				q = css[p]
				p++
			}
			vStart := p
			for p < len(css) {
				if q != 0 {
					if css[p] == q {
						break
					}
				} else if css[p] == ')' || isSpace(css[p]) {
					break
				}
				p++
			}
			vEnd := p
			if q != 0 && p < len(css) && css[p] == q {
				p++
			}
			for p < len(css) && isSpace(css[p]) {
				p++
			}
			if p < len(css) && css[p] == ')' {
				p++
			}
			rawVal := strings.TrimSpace(string(css[vStart:vEnd]))
			if repl, ok := su.rewrite(rawVal, "url"); ok {
				changed = true
				out.Write(css[i : i+4])
				// preserve spacing/quote around the value
				prefix := css[i+4 : vStart]
				out.Write(prefix)
				if q != 0 {
					escaped := strings.ReplaceAll(strings.ReplaceAll(repl, `\`, `\\`), string(q), `\`+string(q))
					out.WriteString(escaped)
					// find closing quote and rest of url(...)
					rest := css[vEnd:p]
					out.Write(rest)
				} else {
					out.WriteString(strings.ReplaceAll(repl, " ", "%20"))
					out.Write(css[vEnd:p])
				}
				i = p
				continue
			}
			out.Write(css[i:p])
			i = p
			continue
		}
		if css[i] == '@' && hasFoldPrefix(css[i:], "@import") {
			p := i + len("@import")
			for p < len(css) && isSpace(css[p]) {
				p++
			}
			if p < len(css) && (css[p] == '"' || css[p] == '\'') {
				q := css[p]
				vStart := p + 1
				end := bytes.IndexByte(css[vStart:], q)
				if end >= 0 {
					vEnd := vStart + end
					rawVal := string(css[vStart:vEnd])
					if repl, ok := su.rewrite(rawVal, "import"); ok {
						changed = true
						out.Write(css[i:vStart])
						escaped := strings.ReplaceAll(strings.ReplaceAll(repl, `\`, `\\`), string(q), `\`+string(q))
						out.WriteString(escaped)
						out.WriteByte(q)
						i = vEnd + 1
						continue
					}
				}
			}
		}
		out.WriteByte(css[i])
		i++
	}
	if !changed {
		return "", false
	}
	return out.String(), true
}

func isIdentStart(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '@' || c == '-' || c == '_'
}

func hasFoldPrefix(b []byte, prefix string) bool {
	if len(b) < len(prefix) {
		return false
	}
	return strings.EqualFold(string(b[:len(prefix)]), prefix)
}

// sortLinks returns unique links in first-seen order.
func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
