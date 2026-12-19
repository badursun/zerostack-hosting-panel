// Package holding describes the pages origin serves instead of a suspended or maintenance
// site: the settings the panel edits, their validation, and the escaped HTML renderer shared
// by origin and the panel preview.
package holding

import (
	"bytes"
	"encoding/base64"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

const (
	TemplatePlain   = "plain"
	TemplateLogo    = "logo"
	TemplateContact = "contact"

	ModeSuspended   = "suspended"
	ModeMaintenance = "maintenance"

	// MaxLogoBytes is the most a holding page logo may weigh.
	MaxLogoBytes = 200 << 10
	// StoreSite is the content-store namespace that holds logos. It cannot collide with a
	// generated site id, which uses only hexadecimal characters after "s_".
	StoreSite = "s_holding"
)

// Logo describes a stored logo object in the content store.
type Logo struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
	Type   string `json:"type"`
}

// Page is the editable holding page. Text is plain text and is escaped when rendered.
type Page struct {
	Template string `json:"template"`
	Title    string `json:"title"`
	Text     string `json:"text"`
	Logo     *Logo  `json:"logo,omitempty"`
}

// Contact is the single "Contact details for customers" setting, used by the contact page and
// by the notices sent to the owner of a site.
type Contact struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`
	Website string `json:"website"`
}

// Error is a validation refusal with a code the panel translates.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

func errCode(code string) error { return &Error{Code: code} }

var hashPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func controlFree(s string, allowNewline bool) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			if allowNewline && (r == '\n' || r == '\t') {
				continue
			}
			return false
		}
	}
	return true
}

// ValidLogoRef checks the reference to a stored logo without touching the store.
func ValidLogoRef(l Logo) bool {
	if !hashPattern.MatchString(l.SHA256) || l.Size <= 0 || l.Size > MaxLogoBytes {
		return false
	}
	return l.Type == "image/png" || l.Type == "image/jpeg" || l.Type == "image/webp"
}

// NormalizePage trims and checks a page. The template defaults to plain.
func NormalizePage(p Page) (Page, error) {
	p.Template = strings.ToLower(strings.TrimSpace(p.Template))
	if p.Template == "" {
		p.Template = TemplatePlain
	}
	if p.Template != TemplatePlain && p.Template != TemplateLogo && p.Template != TemplateContact {
		return Page{}, errCode("holding.invalid_template")
	}
	p.Title = strings.TrimSpace(p.Title)
	if utf8.RuneCountInString(p.Title) > 200 || !controlFree(p.Title, false) {
		return Page{}, errCode("holding.invalid_title")
	}
	p.Text = strings.ReplaceAll(strings.TrimSpace(p.Text), "\r\n", "\n")
	p.Text = strings.ReplaceAll(p.Text, "\r", "\n")
	if utf8.RuneCountInString(p.Text) > 4000 || !controlFree(p.Text, true) {
		return Page{}, errCode("holding.invalid_text")
	}
	if p.Logo != nil {
		if !ValidLogoRef(*p.Logo) {
			return Page{}, errCode("holding.invalid_logo")
		}
		ref := *p.Logo
		p.Logo = &ref
	}
	return p, nil
}

// DetectLogoType validates logo bytes by their content (never their name) and returns the MIME
// type. SVG and every other format are refused.
func DetectLogoType(data []byte) (string, error) {
	if len(data) == 0 {
		return "", errCode("holding.invalid_logo")
	}
	if len(data) > MaxLogoBytes {
		return "", errCode("holding.logo_too_large")
	}
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}):
		return "image/png", nil
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		return "image/jpeg", nil
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", nil
	default:
		return "", errCode("holding.logo_type")
	}
}

// DataURI turns stored logo bytes into the inline image used by a holding page. The page has
// no second request and works wherever the site host is answered from.
func DataURI(l Logo, data []byte) (string, error) {
	typ, err := DetectLogoType(data)
	if err != nil {
		return "", err
	}
	if l.Type != "" && l.Type != typ {
		return "", errCode("holding.logo_type")
	}
	return "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

// NormalizeContact trims and validates the single contact setting.
func NormalizeContact(c Contact) (Contact, error) {
	c.Name = strings.TrimSpace(c.Name)
	c.Phone = strings.TrimSpace(c.Phone)
	c.Email = strings.TrimSpace(c.Email)
	c.Website = strings.TrimSpace(c.Website)
	if utf8.RuneCountInString(c.Name) > 120 || !controlFree(c.Name, false) {
		return Contact{}, errCode("holding.invalid_contact_name")
	}
	if utf8.RuneCountInString(c.Phone) > 60 || !controlFree(c.Phone, false) {
		return Contact{}, errCode("holding.invalid_contact_phone")
	}
	if c.Email != "" {
		if len(c.Email) > 254 || strings.ContainsAny(c.Email, "\r\n\t ") || !validEmail(c.Email) {
			return Contact{}, errCode("holding.invalid_contact_email")
		}
	}
	if c.Website != "" {
		if strings.ContainsAny(c.Website, "\r\n\t ") || !controlFree(c.Website, false) {
			return Contact{}, errCode("holding.invalid_contact_website")
		}
		if !strings.Contains(c.Website, "://") {
			c.Website = "https://" + c.Website
		}
		u, err := url.Parse(c.Website)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || len(c.Website) > 300 || u.User != nil {
			return Contact{}, errCode("holding.invalid_contact_website")
		}
	}
	return c, nil
}

func validEmail(s string) bool {
	if s == "" || s != strings.TrimSpace(s) || strings.ContainsAny(s, "\r\n\t ") {
		return false
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return false
	}
	local, domain, ok := strings.Cut(s, "@")
	return ok && local != "" && domain != "" && strings.Contains(domain, ".") && !strings.HasPrefix(domain, ".") && !strings.HasSuffix(domain, ".")
}

// RenderOptions is everything one rendered holding page needs.
type RenderOptions struct {
	Lang        string
	Mode        string // ModeSuspended or ModeMaintenance
	Page        Page
	Contact     Contact
	LogoDataURI string
}

var catalogs = sync.OnceValue(func() i18n.Catalogs {
	c, _ := i18n.Load()
	return c
})

const holdingCSS = `:root{color-scheme:light dark}*{box-sizing:border-box}html,body{margin:0;min-height:100%}body{display:grid;place-items:center;padding:24px;background:Canvas;color:CanvasText;font:16px/1.55 system-ui,-apple-system,"Segoe UI",Roboto,sans-serif}main{width:100%;max-width:32rem;text-align:center}.logo{display:block;width:auto;max-width:min(15rem,65%);max-height:7rem;margin:0 auto 20px}h1{margin:0 0 10px;font-size:1.55rem;line-height:1.2;font-weight:650}.text{margin:0;white-space:pre-line;opacity:.78}.contact{margin-top:24px;padding-top:18px;border-top:1px solid color-mix(in oklab,CanvasText 16%,transparent);text-align:start}.contact h2{margin:0 0 8px;font-size:1rem;font-weight:650}.contact p{margin:4px 0}.contact .label{opacity:.65;margin-inline-end:.5em}.contact a{color:inherit}`

// Render builds the complete holding page. Built-in default words follow the public page
// language; custom fields are plain text and are escaped here. No script or external resource
// is ever emitted.
func Render(o RenderOptions) []byte {
	c := catalogs()
	lang := o.Lang
	if lang == "" {
		lang = i18n.Source
	}
	esc := htmlEscape
	mode := o.Mode
	if mode != ModeMaintenance {
		mode = ModeSuspended
	}
	title := strings.TrimSpace(o.Page.Title)
	if title == "" {
		if mode == ModeMaintenance {
			title = c.T(lang, "holding.maintenance.title")
		} else {
			title = c.T(lang, "public.unavailable.title")
		}
	}
	text := strings.TrimSpace(o.Page.Text)
	if text == "" {
		if mode == ModeMaintenance {
			text = c.T(lang, "holding.maintenance.text")
		} else {
			text = c.T(lang, "public.unavailable.body")
		}
	}
	var b strings.Builder
	b.Grow(1600)
	b.WriteString(`<!doctype html><html lang="`)
	b.WriteString(esc(lang))
	b.WriteString(`"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><meta name="color-scheme" content="light dark"><title>`)
	b.WriteString(esc(title))
	b.WriteString(`</title><style>`)
	b.WriteString(holdingCSS)
	b.WriteString(`</style></head><body><main>`)
	if o.Page.Template == TemplateLogo && strings.HasPrefix(o.LogoDataURI, "data:image/") && !strings.ContainsAny(o.LogoDataURI, "\"<>&") {
		b.WriteString(`<img class="logo" src="`)
		b.WriteString(o.LogoDataURI) // base64 made by DataURI; nothing to escape
		b.WriteString(`" alt="">`)
	}
	b.WriteString(`<h1>`)
	b.WriteString(esc(title))
	b.WriteString(`</h1><p class="text">`)
	b.WriteString(esc(text))
	b.WriteString(`</p>`)
	if o.Page.Template == TemplateContact {
		b.WriteString(renderContact(o.Contact, c, lang, esc))
	}
	b.WriteString(`</main></body></html>`)
	return []byte(b.String())
}

func renderContact(k Contact, c i18n.Catalogs, lang string, esc func(string) string) string {
	if k.Name == "" && k.Phone == "" && k.Email == "" && k.Website == "" {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<section class="contact" aria-labelledby="holding-contact"><h2 id="holding-contact">`)
	b.WriteString(esc(c.T(lang, "holding.contact.heading")))
	b.WriteString(`</h2>`)
	if k.Name != "" {
		b.WriteString(`<p class="contact-name">`)
		b.WriteString(esc(k.Name))
		b.WriteString(`</p>`)
	}
	row := func(label, value, href string) {
		if value == "" {
			return
		}
		b.WriteString(`<p><span class="label">`)
		b.WriteString(esc(c.T(lang, label)))
		b.WriteString(`</span>`)
		if href != "" {
			b.WriteString(`<a href="`)
			b.WriteString(esc(href))
			b.WriteString(`" rel="noopener noreferrer">`)
			b.WriteString(esc(value))
			b.WriteString(`</a>`)
		} else {
			b.WriteString(esc(value))
		}
		b.WriteString(`</p>`)
	}
	phoneHref := ""
	if k.Phone != "" {
		var p strings.Builder
		for _, r := range k.Phone {
			if r >= '0' && r <= '9' || r == '+' || r == '-' || r == ' ' || r == '(' || r == ')' || r == '.' {
				p.WriteRune(r)
			}
		}
		if p.Len() > 0 {
			phoneHref = "tel:" + strings.ReplaceAll(p.String(), " ", "")
		}
	}
	row("holding.contact.phone", k.Phone, phoneHref)
	emailHref := ""
	if k.Email != "" {
		emailHref = "mailto:" + k.Email
	}
	row("holding.contact.email", k.Email, emailHref)
	webHref := ""
	if k.Website != "" {
		if u, err := url.Parse(k.Website); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
			webHref = k.Website
		}
	}
	row("holding.contact.website", k.Website, webHref)
	b.WriteString(`</section>`)
	return b.String()
}

func htmlEscape(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&#34;")
		case '\'':
			b.WriteString("&#39;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
