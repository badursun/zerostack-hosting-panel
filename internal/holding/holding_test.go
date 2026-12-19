package holding

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestNormalizePageAndTemplate(t *testing.T) {
	p, err := NormalizePage(Page{Template: " PLAIN ", Title: "  Hi  ", Text: " line 1\r\nline 2 "})
	if err != nil || p.Template != TemplatePlain || p.Title != "Hi" || p.Text != "line 1\nline 2" {
		t.Fatalf("normalize: %+v %v", p, err)
	}
	for _, tmpl := range []string{TemplateLogo, TemplateContact, ""} {
		if _, err := NormalizePage(Page{Template: tmpl}); err != nil {
			t.Fatalf("template %q: %v", tmpl, err)
		}
	}
	bad := []Page{
		{Template: "html"},
		{Title: strings.Repeat("a", 201)},
		{Title: "bad\x00title"},
		{Text: strings.Repeat("a", 4001)},
		{Logo: &Logo{SHA256: "x", Size: 1, Type: "image/png"}},
		{Logo: &Logo{SHA256: strings.Repeat("a", 64), Size: MaxLogoBytes + 1, Type: "image/png"}},
		{Logo: &Logo{SHA256: strings.Repeat("a", 64), Size: 1, Type: "image/svg+xml"}},
	}
	for i, p := range bad {
		if _, err := NormalizePage(p); err == nil {
			t.Errorf("case %d should fail: %+v", i, p)
		}
	}
}

func TestDetectLogoTypeUsesContentOnly(t *testing.T) {
	png := append([]byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}, make([]byte, 20)...)
	jpeg := append([]byte{0xff, 0xd8, 0xff, 0xe0}, make([]byte, 20)...)
	webp := append([]byte("RIFF\x00\x00\x00\x00WEBP"), make([]byte, 20)...)
	for want, data := range map[string][]byte{"image/png": png, "image/jpeg": jpeg, "image/webp": webp} {
		got, err := DetectLogoType(data)
		if err != nil || got != want {
			t.Fatalf("%s: got %q %v", want, got, err)
		}
		uri, err := DataURI(Logo{Type: want}, data)
		if err != nil || !strings.HasPrefix(uri, "data:"+want+";base64,") {
			t.Fatalf("%s data uri: %q %v", want, uri, err)
		}
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for _, bad := range [][]byte{svg, []byte("GIF89a...."), nil, bytes.Repeat([]byte{1}, MaxLogoBytes+1)} {
		if _, err := DetectLogoType(bad); err == nil {
			t.Errorf("accepted invalid logo (%d bytes)", len(bad))
		}
	}
}

func TestNormalizeContact(t *testing.T) {
	c, err := NormalizeContact(Contact{Name: " Gallery ", Phone: " +1 555 0100 ", Email: " hello@example.com ", Website: "example.com"})
	if err != nil || c.Name != "Gallery" || c.Email != "hello@example.com" || c.Website != "https://example.com" {
		t.Fatalf("contact: %+v %v", c, err)
	}
	for _, bad := range []Contact{
		{Email: "not-an-email"},
		{Email: "a@b.c\r\nBcc: x@y.z"},
		{Website: "javascript:alert(1)"},
		{Website: "ftp://example.com"},
		{Name: strings.Repeat("a", 121)},
		{Phone: "123\x00"},
	} {
		if _, err := NormalizeContact(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestRenderDefaultsAndEscaping(t *testing.T) {
	def := string(Render(RenderOptions{Lang: "en", Mode: ModeSuspended, Page: Page{Template: TemplatePlain}}))
	if len(def) > 2048 {
		t.Fatalf("default suspended page is %d bytes", len(def))
	}
	for _, want := range []string{"Service Unavailable", "This website is temporarily unavailable.", "lang=\"en\""} {
		if !strings.Contains(def, want) {
			t.Errorf("default page lacks %q", want)
		}
	}
	for _, bad := range []string{"http://", "https://", "<script", "<img", "<link", "src=", "@import"} {
		if strings.Contains(def, bad) {
			t.Errorf("default page contains %q", bad)
		}
	}
	tr := string(Render(RenderOptions{Lang: "tr", Mode: ModeMaintenance, Page: Page{Template: TemplatePlain}}))
	if !strings.Contains(tr, "Bu site bakımda") || !strings.Contains(tr, "lang=\"tr\"") {
		t.Fatalf("turkish maintenance defaults missing: %s", tr)
	}
	custom := Page{Template: TemplateContact, Title: `<script>alert("t")</script>`, Text: "A & B <b>bold</b>\nsecond"}
	body := string(Render(RenderOptions{Lang: "en", Mode: ModeMaintenance, Page: custom, Contact: Contact{
		Name: `<i>name</i>`, Phone: "+1 555 0100", Email: "hello@example.com", Website: "https://example.com/?a=1&b=2",
	}}))
	if strings.Contains(body, "<script") || strings.Contains(body, "<b>bold") || strings.Contains(body, "<i>name") {
		t.Fatalf("unescaped user text in page: %s", body)
	}
	for _, want := range []string{"&lt;script&gt;", "A &amp; B &lt;b&gt;bold&lt;/b&gt;", "&lt;i&gt;name&lt;/i&gt;", `href="tel:+15550100"`, `href="mailto:hello@example.com"`, `href="https://example.com/?a=1&amp;b=2"`} {
		if !strings.Contains(body, want) {
			t.Errorf("contact page lacks %q", want)
		}
	}
	logo := string(Render(RenderOptions{Lang: "en", Mode: ModeSuspended, Page: Page{Template: TemplateLogo}, LogoDataURI: "data:image/png;base64,AAAA"}))
	if !strings.Contains(logo, `<img class="logo" src="data:image/png;base64,AAAA" alt="">`) {
		t.Fatalf("logo template missing image: %s", logo)
	}
	plain := string(Render(RenderOptions{Lang: "en", Mode: ModeSuspended, Page: Page{Template: TemplatePlain}, LogoDataURI: "data:image/png;base64,AAAA"}))
	if strings.Contains(plain, "<img") {
		t.Fatal("plain template rendered a logo")
	}
	if _, err := NormalizePage(Page{Template: "nope"}); err == nil {
		t.Fatal("expected error")
	}
	var he *Error
	_, err := NormalizePage(Page{Template: "nope"})
	if !errors.As(err, &he) || he.Code != "holding.invalid_template" {
		t.Fatalf("error code: %v", err)
	}
}
