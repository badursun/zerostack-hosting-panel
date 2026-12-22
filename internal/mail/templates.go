package mail

import (
	"errors"
	"fmt"
	stdhtml "html"
	"html/template"
	"io/fs"
	"strings"
	texttemplate "text/template"
	"unicode"
	"unicode/utf8"

	"github.com/badursun/zerostack-hosting-panel/internal/holding"
	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
	"github.com/badursun/zerostack-hosting-panel/internal/sites"
)

// Template names match the event thresholds plus the test e-mail.
const (
	tplRenewal30      = "renewal_30"
	tplRenewal7       = "renewal_7"
	tplRenewal1       = "renewal_1"
	tplRenewalExpired = "renewal_expired"
	tplRenewalDigest  = "renewal_digest"
	tplTest           = "test"
	tplOwner30        = "owner_30"
	tplOwner7         = "owner_7"
	tplOwner1         = "owner_1"
	tplOwnerExpired   = "owner_expired"
)

// TemplateForm is the contact form notification template (P12). It uses the shared layout.
const TemplateForm = "form"

// Templates for the admin notices that used to build their own HTML. Both use the shared
// layout, so every e-mail the panel sends carries the same header and card.
const (
	TemplateQuarantineReport = "quarantine_report"
	TemplateHealthDaily      = "health_daily"
)

// TemplateName maps an event threshold to its template folder.
func TemplateName(threshold string) string {
	switch threshold {
	case "30":
		return tplRenewal30
	case "7":
		return tplRenewal7
	case "1":
		return tplRenewal1
	case "expired":
		return tplRenewalExpired
	case "digest":
		return tplRenewalDigest
	}
	return ""
}

// OwnerTemplateName maps an event threshold to the owner notice template folder.
func OwnerTemplateName(threshold string) string {
	switch threshold {
	case "30":
		return tplOwner30
	case "7":
		return tplOwner7
	case "1":
		return tplOwner1
	case "expired":
		return tplOwnerExpired
	}
	return ""
}

// OwnerRenewalData is what the customer-facing expiry notice receives. It deliberately has no
// panel address or other internal information.
type OwnerRenewalData struct {
	Site     string
	Domain   string
	Expires  string
	DaysLeft int
	DaysAgo  int
	Contact  holding.Contact
}

// RenewalData is what a single-site reminder template receives.
type RenewalData struct {
	Site     string
	Domain   string
	Expires  string
	DaysLeft int
	DaysAgo  int
	PanelURL string
}

// DigestItem is one site in the daily digest.
type DigestItem struct {
	Site     string
	Domain   string
	Expires  string
	DaysLeft int
	DaysAgo  int
}

// DigestData is what the digest template receives.
type DigestData struct {
	Count    int
	Sites    []DigestItem
	PanelURL string
}

// TestData is what the test e-mail template receives.
type TestData struct {
	Date     string
	Time     string
	PanelURL string
}

// FormField is one visitor field shown as label (the form field name) above its value.
// Value is untrusted text from a website visitor; templates escape it.
type FormField struct {
	Name  string
	Value string
}

// FormMessage is one message in a contact form notification e-mail.
type FormMessage struct {
	Title    string // "Message 1 of 2"; empty for a single message
	Page     string
	Received string
	Fields   []FormField
}

// FormData is what the contact form notification template receives.
type FormData struct {
	Subject  string
	Site     string
	Messages []FormMessage
}

// QuarantineReportSite is one site row in the daily quarantine report.
type QuarantineReportSite struct {
	Site      string
	CountText string
}

// QuarantineReportData is what the quarantine report template receives. Lines holds the plain
// text lines (built from the message catalog), while Sites drives the HTML rows.
type QuarantineReportData struct {
	Sites []QuarantineReportSite
	Lines []string
}

// HealthDailySite is one worsened site in the daily health notice.
type HealthDailySite struct {
	Site   string
	Domain string
	Reason string
}

// HealthDailyData is what the daily health notice template receives. Lines holds the plain
// text lines; Sites drives the HTML rows.
type HealthDailyData struct {
	Sites []HealthDailySite
	Lines []string
}

// FieldLabel turns a visitor's form field name into a readable label: underscores become
// spaces and the first letter is capitalized using the language's rules (in Turkish i -> İ).
func FieldLabel(lang, name string) string {
	s := strings.TrimSpace(strings.ReplaceAll(name, "_", " "))
	r, size := utf8.DecodeRuneInString(s)
	if size == 0 || !unicode.IsLetter(r) {
		return s
	}
	if strings.HasPrefix(lang, "tr") {
		switch r {
		case 'i':
			r = 'İ'
		case 'ı':
			r = 'I'
		default:
			r = unicode.ToUpper(r)
		}
	} else {
		r = unicode.ToUpper(r)
	}
	return string(r) + s[size:]
}

// FormatDate formats a stored YYYY-MM-DD date for a language in the business date layout.
func FormatDate(lang, date string) string {
	d, err := sites.ParseDate(date)
	if err != nil {
		return date
	}
	return i18n.FormatDate(lang, d.Y, d.M, d.D)
}

// mailFile reads a template file for lang, falling back to English when the language does
// not provide it (ADR-0007: partial translations fall back per file).
func mailFile(lang, name, file string) ([]byte, error) {
	fsys := i18n.MailFS()
	b, err := fs.ReadFile(fsys, lang+"/"+name+"/"+file)
	if err == nil {
		return b, nil
	}
	if errors.Is(err, fs.ErrNotExist) && lang != i18n.Source {
		if b, err2 := fs.ReadFile(fsys, i18n.Source+"/"+name+"/"+file); err2 == nil {
			return b, nil
		}
	}
	return nil, err
}

// RenderTemplate renders subject, plain text and HTML body of a named template.
func RenderTemplate(lang, name string, data any) (subject, text, html string, err error) {
	subjSrc, err := mailFile(lang, name, "subject.txt")
	if err != nil {
		return "", "", "", fmt.Errorf("template %s/%s subject: %w", lang, name, err)
	}
	if subject, err = execText(lang, name+"/subject", string(subjSrc), data); err != nil {
		return "", "", "", err
	}
	textSrc, err := mailFile(lang, name, "body.txt")
	if err != nil {
		return "", "", "", fmt.Errorf("template %s/%s text: %w", lang, name, err)
	}
	if text, err = execText(lang, name+"/body", string(textSrc), data); err != nil {
		return "", "", "", err
	}
	htmlSrc, err := mailFile(lang, name, "body.html")
	if err != nil {
		return "", "", "", fmt.Errorf("template %s/%s html: %w", lang, name, err)
	}
	// body.html only defines the words of one e-mail; the shared layout draws it. Owner notices
	// use a layout without the panel button or any panel address.
	layoutFile := "layout.html"
	if strings.HasPrefix(name, "owner_") {
		layoutFile = "layout-owner.html"
	}
	layout, err := fs.ReadFile(i18n.MailFS(), layoutFile)
	if err != nil {
		return "", "", "", fmt.Errorf("mail layout: %w", err)
	}
	ht := template.New(name + "/html").Funcs(template.FuncMap{
		"lang": func() string { return lang },
		"t":    func(key string) string { return i18n.Text(lang, key) },
		"nl2br": func(s string) template.HTML {
			return nl2br(s)
		},
		"fieldLabel": func(name string) string { return FieldLabel(lang, name) },
	})
	for _, src := range [][]byte{layout, htmlSrc} {
		if ht, err = ht.Parse(string(src)); err != nil {
			return "", "", "", fmt.Errorf("template %s/%s html: %w", lang, name, err)
		}
	}
	var b strings.Builder
	if err := ht.Execute(&b, data); err != nil {
		return "", "", "", fmt.Errorf("template %s/%s html: %w", lang, name, err)
	}
	html = b.String()
	// Subjects end up in a header: no line breaks or control characters, whatever the data holds.
	return cleanHeader(subject), text, html, nil
}

func execText(lang, name, src string, data any) (string, error) {
	t, err := texttemplate.New(name).Funcs(texttemplate.FuncMap{
		"lang":       func() string { return lang },
		"t":          func(key string) string { return i18n.Text(lang, key) },
		"fieldLabel": func(name string) string { return FieldLabel(lang, name) },
	}).Parse(src)
	if err != nil {
		return "", fmt.Errorf("template %s: %w", name, err)
	}
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", fmt.Errorf("template %s: %w", name, err)
	}
	return b.String(), nil
}

// nl2br escapes untrusted text for HTML and turns its line breaks into <br>. Visitor text is
// never treated as markup: escaping happens before the result is marked safe for the template.
func nl2br(s string) template.HTML {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	escaped := stdhtml.EscapeString(s)
	return template.HTML(strings.ReplaceAll(escaped, "\n", "<br>"))
}
