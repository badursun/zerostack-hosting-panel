package publish

import (
	"bytes"
	"context"
	"html"
	"net/url"
	"regexp"
	"slices"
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
	formTagRe   = regexp.MustCompile(`(?is)^<form\b`)
	formEndRe   = regexp.MustCompile(`(?i)</form\s*>`)
	bodyEndRe   = regexp.MustCompile(`(?i)</body\s*>`)
	fieldTagRe  = regexp.MustCompile(`(?is)<(input|textarea|select)\b[^>]*>`)
	tagAttrRe   = regexp.MustCompile(`(?is)\s([a-z][a-z0-9_:.-]*)(?:\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'>]+)))?`)
	contactRe   = regexp.MustCompile(`(?i)mail|mesaj|message|telefon|phone|iletisim|contact|talep|teklif`)
	helperRe    = regexp.MustCompile(`(?i)<script\b[^>]*/_zerostack/form-helper\.js`)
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
	hasBase := baseTagRe.Match(text)
	for _, at := range htmlPartRe.FindAllIndex(text, -1) {
		tag := text[at[0]:at[1]]
		if !formTagRe.Match(tag) {
			continue
		}
		body := text[at[1]:]
		if end := formEndRe.FindIndex(body); end != nil {
			body = body[:end[0]]
		}
		f := formAt{start: at[0], end: at[1]}
		f.Path, f.Index, f.Line, f.Before = pth, len(out), 1+bytes.Count(text[:at[0]], []byte("\n")), string(tag)
		f.Fields = []string{}
		contact := false
		for _, field := range fieldTagRe.FindAll(body, -1) {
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
	}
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
			plan.Forms = append(plan.Forms, f.FoundForm)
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
	if helperRe.Match(text) {
		return text
	}
	at := len(text)
	if ends := bodyEndRe.FindAllIndex(text, -1); len(ends) > 0 {
		at = ends[len(ends)-1][0]
	}
	return slices.Concat(text[:at], []byte(formHelperTag+"\n"), text[at:])
}
