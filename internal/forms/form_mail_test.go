package forms

import (
	"context"
	"strings"
	"testing"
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
	for _, bad := range []string{"<script", "<img", "<a ", "href="} {
		if strings.Contains(html, bad) {
			t.Errorf("HTML body contains %q", bad)
		}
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
