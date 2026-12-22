package publish

import (
	"bytes"
	"context"
	"html"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/badursun/zerostack-hosting-panel/internal/content"
)

// Contact forms of old sites post to a script that is not there any more. PlanForms finds them and
// ConnectForms gives them to ZeroStack (ADR-0021): the target changes and the page loads the helper.
// Everything else of a page stays byte for byte as it was.

const (
	FormAction = "/_zerostack/form"
	FormHelper = "/_zerostack/form-helper.js"

	formHelperTag = `<script src="` + FormHelper + `" defer></script>`

	// Bounds on one plan and one page. A page with more forms or fields than this is left with
	// the forms that were found first; it cannot make the plan unbounded.
	maxFormsPerPage    = 200
	maxFormsPerPlan    = 1000
	maxFieldsPerForm   = 200
	maxFieldsCollected = 10000
	maxFormTagBytes    = 64 << 10
)

// What a form does now.
const (
	FormBroken    = "broken"    // its target is not on the site
	FormNoTarget  = "no_target" // posts to the page itself, which cannot take it
	FormExternal  = "external"  // goes to another server
	FormWorks     = "works"     // leads to a page of the site, such as a search page
	FormConnected = "connected"
)

// Why a form cannot be connected.
const (
	FormHasPassword = "password" // a sign-in form: its content must not go into an e-mail
	FormHasFiles    = "files"    // files are not taken
	FormHasBase     = "base"     // <base> gives addresses of the page another meaning
)

// FoundForm is one form of a site.
type FoundForm struct {
	Path      string   `json:"path"`
	Index     int      `json:"index"` // the how many-th form of the page, from 0
	Line      int      `json:"line"`
	State     string   `json:"state"`
	Target    string   `json:"target"` // as it is written
	Fields    []string `json:"fields"`
	Suggested bool     `json:"suggested"` // looks like a contact form that does not work
	Reason    string   `json:"reason,omitempty"`
	Before    string   `json:"before"` // the tag as it is
	After     string   `json:"after"`  // and as it would be; empty when it cannot be connected
}

// FormsPlan is what connecting would change. Making it changes nothing.
type FormsPlan struct {
	Generation int64       `json:"generation"`
	Forms      []FoundForm `json:"forms"`
}

// FormPick names one form of a plan.
type FormPick struct {
	Path  string `json:"path"`
	Index int    `json:"index"`
}

var (
	tagAttrRe   = regexp.MustCompile(`(?is)\s([a-z][a-z0-9_:.-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)
	contactRe   = regexp.MustCompile(`(?i)mail|mesaj|message|telefon|phone|iletisim|contact|talep|teklif`)
	quietFields = []string{"submit", "button", "reset", "image", "hidden"}
)

type formAt struct {
	FoundForm
	start, end int // of the opening tag
}

// tagAttr returns the value of an attribute of an opening tag.
func tagAttr(tag []byte, name string) (string, bool) {
	for _, m := range tagAttrRe.FindAllSubmatch(tag, -1) {
		if strings.EqualFold(string(m[1]), name) {
			return html.UnescapeString(string(firstNonNil(m[2], m[3], m[4]))), true
		}
	}
	return "", false
}

// connectedTag is the opening tag with ZeroStack as its target.
func connectedTag(tag []byte) string {
	var out bytes.Buffer
	last := 0
	for _, at := range tagAttrRe.FindAllSubmatchIndex(tag, -1) {
		switch strings.ToLower(string(tag[at[2]:at[3]])) {
		case "action", "method", "enctype", "accept-charset", "data-zerostack-form":
			out.Write(tag[last:at[0]])
			last = at[1]
		}
	}
	rest := strings.TrimRight(strings.TrimSuffix(strings.TrimRight(string(tag[last:]), " \t\r\n"), ">"), " \t\r\n/")
	out.WriteString(rest)
	// The charset matters for pages in another encoding when the form is sent without the helper.
	out.WriteString(` action="` + FormAction + `" method="post" accept-charset="utf-8" data-zerostack-form>`)
	return out.String()
}

// findForms returns the forms of a page in order; those in comments and scripts are not forms.
func findForms(pth string, text []byte, exists func(string) bool) []formAt {
	var out []formAt
	hasBase := hasBaseHref(text)

	// Field tags are found once for the whole page; each form then reads the fields inside its body.
	type fieldSpan struct{ start, end int }
	var fields []fieldSpan
	forEachNamedOpenTagFold(text, []string{"input", "textarea", "select"}, func(start, end int) bool {
		if len(fields) >= maxFieldsCollected {
			return false
		}
		fields = append(fields, fieldSpan{start, end})
		return true
	})

	// Closing tags are looked up in increasing order, so the whole page is still scanned once.
	closeHave, closeDone := false, false
	var closeStart, closeEnd int
	closingAtOrAfter := func(from int) (int, int, bool) {
		if closeHave && closeStart >= from {
			return closeStart, closeEnd, true
		}
		if closeDone {
			return 0, 0, false
		}
		start, end, ok := findCloseTagFold(text, from, "form")
		if !ok {
			closeDone = true
			closeHave = false
			return 0, 0, false
		}
		closeStart, closeEnd, closeHave = start, end, true
		return start, end, true
	}

	line, lineAt := 1, 0
	forEachHTMLPart(text, func(start, end int) bool {
		if len(out) >= maxFormsPerPage {
			return false
		}
		tag := text[start:end]
		if !tagNameFold(tag, "form") || len(tag) > maxFormTagBytes {
			return true
		}
		line += bytes.Count(text[lineAt:start], []byte("\n"))
		lineAt = start
		bodyEnd := len(text)
		if at, _, ok := closingAtOrAfter(end); ok {
			bodyEnd = at
		}
		f := formAt{start: start, end: end}
		f.Path, f.Index, f.Line, f.Before = pth, len(out), line, string(tag)
		f.Fields = []string{}
		contact := false
		examined := 0
		firstField := sort.Search(len(fields), func(i int) bool { return fields[i].start >= end })
		for j := firstField; j < len(fields) && fields[j].start < bodyEnd && examined < maxFieldsPerForm; j++ {
			if fields[j].end > bodyEnd {
				continue
			}
			examined++
			field := text[fields[j].start:fields[j].end]
			kind, _ := tagAttr(field, "type")
			kind = strings.ToLower(kind)
			name, _ := tagAttr(field, "name")
			switch kind {
			case "password":
				f.Reason = FormHasPassword
			case "file":
				if f.Reason == "" {
					f.Reason = FormHasFiles
				}
			}
			contact = contact || kind == "email" || bytes.HasPrefix(bytes.ToLower(field), []byte("<textarea")) || contactRe.MatchString(name)
			if name != "" && !slices.Contains(quietFields, kind) && !slices.Contains(f.Fields, name) && len(f.Fields) < 40 {
				f.Fields = append(f.Fields, name)
			}
		}
		if f.Reason == "" && hasBase {
			f.Reason = FormHasBase
		}
		f.Target, _ = tagAttr(tag, "action")
		_, marked := tagAttr(tag, "data-zerostack-form")
		f.State = formState(pth, f.Target, marked, exists)
		if f.State != FormConnected && f.Reason == "" {
			f.After = connectedTag(tag)
		}
		f.Suggested = f.After != "" && contact && (f.State == FormBroken || f.State == FormNoTarget)
		out = append(out, f)
		return true
	})
	return out
}

func formState(pth, target string, marked bool, exists func(string) bool) string {
	target = strings.TrimSpace(target)
	if marked || target == FormAction {
		return FormConnected
	}
	if target == "" || strings.HasPrefix(target, "#") || strings.HasPrefix(target, "?") {
		return FormNoTarget
	}
	if u, err := url.Parse(target); err == nil && (u.Host != "" || u.Scheme != "" && u.Scheme != "javascript") {
		return FormExternal
	}
	if resolved, ok := resolveReference(pth, target); ok && exists(resolved) {
		return FormWorks
	}
	return FormBroken
}

// pageForms reads a page and finds its forms.
func (p *Publisher) pageForms(reader *content.Reader, site string, ix *content.Index, folded *content.Folded, pth string) ([]byte, []formAt, error) {
	text, err := p.readTextObject(reader, site, ix.Files[pth], maxRewriteText)
	if err != nil {
		return nil, nil, err
	}
	return text, findForms(pth, text, func(target string) bool { return folded.File(target) != "" || folded.Redirect(target) != "" }), nil
}

// PlanForms lists the forms of a site, those that look like broken contact forms first.
func (p *Publisher) PlanForms(ctx context.Context, site string) (FormsPlan, error) {
	plan := FormsPlan{Forms: []FoundForm{}}
	ix, gen, err := p.CurrentIndex(ctx, site)
	if err != nil {
		return plan, err
	}
	if ix == nil {
		return plan, ErrNotFound
	}
	plan.Generation = gen
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return plan, err
	}
	defer reader.Close()
	folded := content.Fold(ix)
	for _, pth := range sortedPaths(ix.Files) {
		if err := ctx.Err(); err != nil {
			return plan, err
		}
		if textKindOf(pth) != kindHTML || ix.Files[pth].Size > maxRewriteText {
			continue
		}
		_, forms, err := p.pageForms(reader, site, ix, folded, pth)
		if err != nil {
			return plan, err
		}
		for _, f := range forms {
			if len(plan.Forms) >= maxFormsPerPlan {
				break
			}
			plan.Forms = append(plan.Forms, f.FoundForm)
		}
		if len(plan.Forms) >= maxFormsPerPlan {
			break
		}
	}
	slices.SortStableFunc(plan.Forms, func(a, b FoundForm) int {
		switch {
		case a.Suggested == b.Suggested:
			return 0
		case a.Suggested:
			return -1
		}
		return 1
	})
	return plan, nil
}

// ConnectForms connects the chosen forms and publishes that as one release. A site that changed
// since the plan is refused.
func (p *Publisher) ConnectForms(ctx context.Context, site string, generation int64, picks []FormPick) error {
	reader, err := content.OpenReader(p.contentDir)
	if err != nil {
		return err
	}
	defer reader.Close()
	return p.edit(ctx, site, "forms", "", func(files map[string]*content.Entry, _ *[]string) error {
		ix, gen, err := p.CurrentIndex(ctx, site)
		if err != nil {
			return err
		}
		if gen != generation {
			return refuse("site.conflict", nil)
		}
		chosen := map[string][]int{}
		for _, pick := range picks {
			if files[pick.Path] == nil || textKindOf(pick.Path) != kindHTML || files[pick.Path].Size > maxRewriteText {
				return refuse("forms.not_found", nil)
			}
			chosen[pick.Path] = append(chosen[pick.Path], pick.Index)
		}
		if len(chosen) == 0 {
			return refuse("forms.not_found", nil)
		}
		folded := content.Fold(ix)
		for pth, indexes := range chosen {
			text, forms, err := p.pageForms(reader, site, ix, folded, pth)
			if err != nil {
				return err
			}
			var out bytes.Buffer
			last := 0
			slices.Sort(indexes)
			for _, i := range slices.Compact(indexes) {
				if i < 0 || i >= len(forms) || forms[i].After == "" {
					return refuse("forms.not_found", nil)
				}
				out.Write(text[last:forms[i].start])
				out.WriteString(forms[i].After)
				last = forms[i].end
			}
			out.Write(text[last:])
			e, err := p.newEntry(site, pth, bytes.NewReader(withFormHelper(out.Bytes())))
			if err != nil {
				return err
			}
			files[pth] = e
		}
		return nil
	})
}

// withFormHelper loads the helper at the end of the page, unless the page does already.
func withFormHelper(text []byte) []byte {
	if hasFormHelper(text) {
		return text
	}
	at := len(text)
	forEachCloseTagFold(text, "body", func(start, _ int) bool {
		at = start
		return true
	})
	return slices.Concat(text[:at], []byte(formHelperTag+"\n"), text[at:])
}

// hasFormHelper reports whether a script tag names the form helper, without rescanning an
// unclosed script tag from every occurrence.
func hasFormHelper(text []byte) bool {
	const needle = "/_zerostack/form-helper.js"
	const name = "script"
	for i := 0; i < len(text); {
		rel := bytes.IndexByte(text[i:], '<')
		if rel < 0 {
			return false
		}
		pos := i + rel
		after := pos + 1 + len(name)
		if after <= len(text) && hasPrefixFoldAt(text, pos+1, name) && (after >= len(text) || !isWordByte(text[after])) {
			j := after
			for j < len(text) && text[j] != '>' {
				j++
			}
			if containsFoldASCII(text[after:j], needle) {
				return true
			}
			if j >= len(text) {
				return false
			}
			i = j + 1
			continue
		}
		i = pos + 1
	}
	return false
}
