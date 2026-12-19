package mail

import (
	"strings"
	"testing"
)

// Visitor text is untrusted: it must be escaped in the HTML body, must never become a link,
// image or markup, and must not be able to inject a header through the subject.
func TestFormTemplateEscapesVisitorInput(t *testing.T) {
	longWord := strings.Repeat("A", 400)
	data := FormData{
		Subject: "New message from Example Bakery\r\nBcc: victim@example.com",
		Site:    "Example Bakery",
		Messages: []FormMessage{{
			Title:    "Message 1 of 2",
			Page:     `/contact"><script>alert("page")</script>`,
			Received: "19 December 2026 15:04",
			Fields: []FormField{
				{Name: `<b>name</b>`, Value: `<script>alert('x')</script>` + "\n" + `<img src=x onerror=alert(1)>` + "\n" + `https://www.example.com/a?b=1&c=2`},
				{Name: "empty", Value: ""},
				{Name: "rtl", Value: "سلام علیکم\nשלום עולם\n🎂👋"},
				{Name: "long", Value: longWord},
			},
		}},
	}
	for _, lang := range []string{"en", "tr"} {
		subject, text, html, err := RenderTemplate(lang, TemplateForm, data)
		if err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if strings.ContainsAny(subject, "\r\n") || strings.Contains(subject, "\x00") {
			t.Fatalf("%s: subject kept header line breaks: %q", lang, subject)
		}
		if !strings.Contains(subject, "New message from Example Bakery") {
			t.Fatalf("%s: subject lost its text: %q", lang, subject)
		}
		if strings.Contains(html, "<script") || strings.Contains(html, "<b>") || strings.Contains(html, "<img src=x") ||
			strings.Count(html, "<img ") != 1 || !strings.Contains(html, `src="cid:`+MailLogoContentID+`"`) {
			t.Fatalf("%s: visitor markup reached the HTML body or the logo is missing: %s", lang, html)
		}
		if strings.Contains(html, "<a ") || strings.Contains(html, "href=") {
			t.Fatalf("%s: HTML body contains a link or anchor: %s", lang, html)
		}
		for _, want := range []string{
			"&lt;script&gt;alert(&#39;x&#39;)&lt;/script&gt;<br>&lt;img src=x onerror=alert(1)&gt;",
			"&lt;b&gt;name&lt;/b&gt;", `dir="auto"`, "سلام علیکم", "שלום עולם", "🎂👋", longWord,
			"overflow-wrap:anywhere", "word-break:break-word",
			"<!doctype html>", `class="card"`, "max-width:560px", "Example Bakery", "/contact",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("%s: HTML body missing %q", lang, want)
			}
		}
		if strings.Contains(html, "Open the panel") || strings.Contains(html, "Paneli aç") {
			t.Errorf("%s: form mail shows the panel button", lang)
		}
		empty := map[string]string{"en": "(empty)", "tr": "(boş)"}[lang]
		if !strings.Contains(html, empty) || !strings.Contains(text, empty) {
			t.Errorf("%s: empty value not shown as %q", lang, empty)
		}
		if !strings.Contains(text, "سلام علیکم\nשלום עולם") || !strings.Contains(text, longWord) {
			t.Errorf("%s: plain text version lost visitor lines: %q", lang, text)
		}
	}
}

func TestFormTemplateSingleMessageHasNoCounter(t *testing.T) {
	data := FormData{
		Subject: "New message from Example Bakery", Site: "Example Bakery",
		Messages: []FormMessage{{
			Page: "/about", Received: "19 December 2026 15:04",
			Fields: []FormField{{Name: "message", Value: "first\nsecond"}},
		}},
	}
	_, text, html, err := RenderTemplate("en", TemplateForm, data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "Message 1 of 1") || strings.Contains(text, "Message 1 of 1") {
		t.Error("single message mail shows a batch counter")
	}
	if !strings.Contains(html, "first<br>second") || !strings.Contains(text, "first\nsecond") {
		t.Errorf("line breaks not kept: html=%q text=%q", html, text)
	}
	if !strings.Contains(text, "Page: /about") || !strings.Contains(text, "Received: 19 December 2026 15:04") {
		t.Errorf("plain text missing page or time: %q", text)
	}
	if strings.Contains(html, "received a new message through its contact form") {
		t.Error("single message mail repeats the title in a sentence")
	}
	if !strings.Contains(html, "<title>New message from Example Bakery</title>") {
		t.Error("single message title is wrong")
	}
	// Who wrote what comes first; page and time come last.
	for _, pair := range [][2]string{
		{"Message", "Page"}, {"first<br>second", "Page"}, {"Page", "Received"},
	} {
		if i, j := strings.Index(html, pair[0]), strings.Index(html, pair[1]); i < 0 || j < 0 || i > j {
			t.Errorf("HTML order: %q should come before %q", pair[0], pair[1])
		}
	}
	if i, j := strings.Index(text, "Message:"), strings.Index(text, "Page: /about"); i < 0 || j < 0 || i > j {
		t.Errorf("plain text order: field should come before page:\n%s", text)
	}
}

func TestFormTemplateMultipleMessagesCountsThemApart(t *testing.T) {
	data := FormData{
		Subject: "New message from Example Bakery", Site: "Example Bakery",
		Messages: []FormMessage{
			{Title: "Message 1 of 2", Page: "/contact", Received: "19 December 2026 15:04", Fields: []FormField{{Name: "first_name", Value: "Ada"}}},
			{Title: "Message 2 of 2", Page: "/about", Received: "19 December 2026 15:05", Fields: []FormField{{Name: "message", Value: "second"}}},
		},
	}
	_, text, html, err := RenderTemplate("en", TemplateForm, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"<title>2 new messages from Example Bakery</title>",
		"received 2 new messages through its contact form",
		"Message 1 of 2", "Message 2 of 2", "First name", "second",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("multi HTML missing %q", want)
		}
	}
	if !strings.Contains(text, "2 new messages arrived through the contact form of Example Bakery.") || !strings.Contains(text, "First name:\nAda") {
		t.Errorf("multi plain text wrong:\n%s", text)
	}
	for _, lang := range []string{"tr"} {
		_, trText, trHTML, err := RenderTemplate(lang, TemplateForm, data)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(trHTML, "2 yeni mesaj") || !strings.Contains(trHTML, "First name") || !strings.Contains(trText, "2 yeni mesaj") {
			t.Errorf("Turkish multi mail wrong:\n%s", trHTML)
		}
	}
}

func TestFieldLabel(t *testing.T) {
	for _, tc := range []struct{ lang, in, want string }{
		{"en", "name", "Name"},
		{"en", "first_name", "First name"},
		{"en", "e-posta", "E-posta"},
		{"en", "iletisim", "Iletisim"},
		{"tr", "ad", "Ad"},
		{"tr", "e-posta", "E-posta"},
		{"tr", "iletisim", "İletisim"},
		{"tr", "isim_listesi", "İsim listesi"},
		{"en", "_hidden", "Hidden"},
		{"en", "1st", "1st"},
		{"en", "", ""},
	} {
		if got := FieldLabel(tc.lang, tc.in); got != tc.want {
			t.Errorf("FieldLabel(%q, %q) = %q, want %q", tc.lang, tc.in, got, tc.want)
		}
	}
}

func TestFormTemplateSubjectStripsControlCharacters(t *testing.T) {
	data := FormData{Subject: "New\x00 message\r\nfrom\x1b Site", Site: "Site", Messages: []FormMessage{{Fields: []FormField{{Name: "a", Value: "b"}}}}}
	subject, _, _, err := RenderTemplate("en", TemplateForm, data)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(subject, "\r\n\x00\x1b") {
		t.Fatalf("control characters in subject: %q", subject)
	}
}

// The listener accepts up to 40 fields per message and 5,000 characters per value.
func TestFormTemplateRendersManyFieldsAndLongValues(t *testing.T) {
	fields := make([]FormField, 0, 40)
	for i := 0; i < 39; i++ {
		fields = append(fields, FormField{Name: "field-" + string(rune('a'+i%26)) + "-" + strings.Repeat("x", i%5), Value: "value-" + strings.Repeat("y", i%7)})
	}
	fields = append(fields, FormField{Name: "message", Value: strings.Repeat("long line of text\n", 300)})
	_, _, html, err := RenderTemplate("en", TemplateForm, FormData{
		Subject: "New message from Example Bakery", Site: "Example Bakery",
		Messages: []FormMessage{{Page: "/contact", Received: "19 December 2026 15:04", Fields: fields}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "Field-") || !strings.Contains(html, "long line of text") {
		t.Fatal("fields missing from rendered HTML")
	}
	if strings.Count(html, `class="line"`) != 40 {
		t.Fatalf("field rows = %d, want 40", strings.Count(html, `class="line"`))
	}
}
