package forms

import (
	"context"
	"strings"
	"testing"

	"github.com/badursun/zerostack-hosting-panel/internal/mail"
)

// A delivered form mail uses the shared notification shell, escapes visitor input and adds no
// Reply-To header or links made from visitor text.
func TestDeliveredFormMailUsesSharedShellAndEscapesFields(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	f.addWaiting(t, []Field{
		{Name: "<script>", Value: "<img src=x onerror=alert(1)>\nline two\nhttps://www.example.com"},
	})
	n, err := f.svc.DeliverDue(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("DeliverDue: %d %v", n, err)
	}
	mails := smtp.snapshot()
	if len(mails) != 1 {
		t.Fatalf("mails = %d", len(mails))
	}
	raw := mails[0].data
	header, _, _ := strings.Cut(raw, "\r\n\r\n")
	if strings.Contains(strings.ToLower(header), "reply-to:") {
		t.Fatalf("form mail has a Reply-To header: %q", header)
	}
	text, html := decodeMailParts(raw)
	for _, want := range []string{
		`class="card"`, "max-width:560px", "border-top:4px solid #2563eb", "Test Site",
		"&lt;script&gt;", "&lt;img src=x onerror=alert(1)&gt;<br>line two<br>https://www.example.com",
		"overflow-wrap:anywhere", "word-break:break-word",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML body missing %q", want)
		}
	}
	for _, bad := range []string{"<script", "<img src=x", "<a ", "href="} {
		if strings.Contains(html, bad) {
			t.Errorf("HTML body contains %q", bad)
		}
	}
	if strings.Count(html, "<img ") != 1 || !strings.Contains(html, `src="cid:`+mail.MailLogoContentID+`"`) {
		t.Errorf("HTML body should carry exactly the inline logo image")
	}
	if !strings.Contains(text, "line two\nhttps://www.example.com") {
		t.Errorf("plain text lost visitor lines: %q", text)
	}
}

func TestPanelTestMessageUsesFormTemplate(t *testing.T) {
	f := newFx(t)
	_, smtp := f.withMail(t, nil)
	if _, err := f.svc.CreateTestMessage(context.Background(), testSite); err != nil {
		t.Fatal(err)
	}
	n, err := f.svc.DeliverDue(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("DeliverDue: %d %v", n, err)
	}
	mails := smtp.snapshot()
	if len(mails) != 1 {
		t.Fatalf("mails = %d", len(mails))
	}
	_, html := decodeMailParts(mails[0].data)
	for _, want := range []string{`class="card"`, "Test Site", "Test", "This is a test message from the forms panel."} {
		if !strings.Contains(html, want) {
			t.Errorf("test message HTML missing %q", want)
		}
	}
}

func TestFormMailDefaultSubjectFollowsLanguage(t *testing.T) {
	f := newFx(t)
	enc, size, err := f.svc.encryptFields(testSite, []Field{{Name: "message", Value: "hello"}})
	if err != nil {
		t.Fatal(err)
	}
	msg := Message{ID: 1, SiteID: testSite, ReceivedAt: f.now.UnixMilli(), FieldsEnc: enc, Size: int64(size), Page: "/contact"}
	site := SiteInfo{ID: testSite, Name: "Test Site", FormsEnabled: true, Settings: DefaultSettings()}
	for _, tc := range []struct{ lang, want string }{
		{"en", "New message from Test Site"},
		{"tr", "Test Site sitesinden yeni mesaj"},
	} {
		subject, text, _, err := f.svc.composeFormMail(context.Background(), tc.lang, site, []Message{msg})
		if err != nil {
			t.Fatal(err)
		}
		if subject != tc.want {
			t.Errorf("%s default subject = %q, want %q", tc.lang, subject, tc.want)
		}
		if tc.lang == "tr" && !strings.Contains(text, "Sayfa: /contact") {
			t.Errorf("tr text missing page label: %q", text)
		}
	}
	site.Settings.Subject = ""
	if subject, _, _, err := f.svc.composeFormMail(context.Background(), "tr", site, []Message{msg}); err != nil || subject != "Test Site sitesinden yeni mesaj" {
		t.Errorf("empty stored subject: %q %v", subject, err)
	}
	site.Settings.Subject = "Hello from {site}"
	for _, lang := range []string{"en", "tr"} {
		if subject, _, _, err := f.svc.composeFormMail(context.Background(), lang, site, []Message{msg}); err != nil || subject != "Hello from Test Site" {
			t.Errorf("%s custom subject = %q %v", lang, subject, err)
		}
	}
}
