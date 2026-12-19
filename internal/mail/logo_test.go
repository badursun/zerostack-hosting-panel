package mail

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/png"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/i18n"
)

func decodePart(t *testing.T, data []byte) []byte {
	t.Helper()
	clean := strings.Join(strings.Fields(string(data)), "")
	out, err := base64.StdEncoding.DecodeString(clean)
	if err != nil {
		t.Fatalf("decode base64 part: %v", err)
	}
	return out
}

// undot reverses RFC 5321 dot-stuffing and removes the final SMTP terminator so the message
// can be handed to the standard MIME parser.
func undot(t *testing.T, raw []byte) []byte {
	t.Helper()
	s := string(raw)
	if !strings.HasSuffix(s, "\r\n.\r\n") {
		t.Fatalf("SMTP data lacks the final terminator: %q", s[len(s)-20:])
	}
	body := strings.TrimSuffix(s, ".\r\n")
	lines := strings.Split(body, "\r\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "..") {
			lines[i] = line[1:]
		}
	}
	return []byte(strings.Join(lines, "\r\n"))
}

func TestMailLogoAssetIsSmallTransparentMarkPNGAtTwiceDisplaySize(t *testing.T) {
	data, err := i18n.MailFS().Open("logo.png")
	if err != nil {
		t.Fatalf("logo.png missing from mail templates: %v", err)
	}
	defer data.Close()
	raw, err := io.ReadAll(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 || len(raw) > 10*1024 {
		t.Fatalf("logo size %d bytes, want <= 10 KB", len(raw))
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		t.Fatal("logo is not a PNG")
	}
	cfg, err := pngConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Width != 64 || cfg.Height != 64 {
		t.Fatalf("logo dimensions %dx%d, want 64x64 (2x of 32x32)", cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatalf("logo corner should be transparent, got alpha %d", a)
	}
	orange := false
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y && !orange; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a>>8 == 255 && r>>8 > 180 && g>>8 > 40 && g>>8 < 150 && b>>8 < 100 {
				orange = true
				break
			}
		}
	}
	if !orange {
		t.Fatal("logo mark has no opaque orange area")
	}
}

func pngConfig(raw []byte) (image.Config, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	return cfg, err
}

func TestSharedLayoutsUseTheEmbeddedLogoOnly(t *testing.T) {
	for _, tc := range goldenCases() {
		for _, lang := range []string{"en", "tr"} {
			_, _, html, err := RenderTemplate(lang, tc.name, tc.data(lang))
			if err != nil {
				t.Fatalf("%s/%s: %v", lang, tc.name, err)
			}
			for _, want := range []string{
				`src="cid:` + MailLogoContentID + `"`, `width="32"`, `height="32"`, `alt=""`,
				`width:32px;height:32px`, `>ZeroStack</td>`, `padding:18px 32px 0`,
			} {
				if !strings.Contains(html, want) {
					t.Errorf("%s/%s: HTML lacks %q", lang, tc.name, want)
				}
			}
			if strings.Count(html, "<img ") != 1 || strings.Count(html, "cid:") != 1 {
				t.Errorf("%s/%s: expected exactly one inline logo image", lang, tc.name)
			}
			if strings.Contains(html, "src=\"http") || strings.Contains(html, "src='http") {
				t.Errorf("%s/%s: logo uses a remote URL", lang, tc.name)
			}
		}
	}
	// Owner notices carry the same header brand, while their plain text stays unbranded.
	for _, lang := range []string{"en", "tr"} {
		for _, name := range []string{tplOwner30, tplOwner7, tplOwner1, tplOwnerExpired} {
			_, text, html, err := RenderTemplate(lang, name, OwnerRenewalData{Site: "Bakery", Domain: "bakery.example.com", Expires: "x", DaysLeft: 7})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Count(html, "<img ") != 1 || strings.Count(html, "cid:") != 1 ||
				!strings.Contains(html, `src="cid:`+MailLogoContentID+`"`) || !strings.Contains(html, `alt=""`) || strings.Count(html, "ZeroStack") != 1 {
				t.Errorf("%s/%s owner layout missing exactly one inline logo mark with one live wordmark", lang, name)
			}
			if strings.Contains(strings.ToLower(text), "zerostack") {
				t.Errorf("%s/%s owner plain text names the software", lang, name)
			}
		}
	}
}

func TestSMTPInlineLogoMIMEIsRelatedInsideAlternative(t *testing.T) {
	f := startFakeSMTP(t, nil)
	provider := NewSMTPProvider(SMTPConfig{Host: "127.0.0.1", Port: f.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"})
	for _, tc := range goldenCases() {
		for _, lang := range []string{"en", "tr"} {
			subject, text, html, err := RenderTemplate(lang, tc.name, tc.data(lang))
			if err != nil {
				t.Fatal(err)
			}
			key := "logo-test-" + lang + "-" + tc.name
			m := Message{
				Key: key, MessageID: "<logo-test@panel.example.com>",
				From: "ZeroStack <no-reply@example.com>", To: "admin@example.com",
				Subject: subject, Text: text, HTML: html, Helo: "panel.example.com",
			}
			f.mu.Lock()
			f.data = nil
			f.mu.Unlock()
			res, err := provider.Send(context.Background(), m, key)
			if err != nil || res.Outcome != Accepted {
				t.Fatalf("%s/%s: SMTP send failed: %+v %v", lang, tc.name, res, err)
			}
			f.mu.Lock()
			raw := append([]byte(nil), f.data...)
			f.mu.Unlock()
			// The fake SMTP server captured the real DATA payload; parse it with the standard library.
			parsed, err := mail.ReadMessage(bytes.NewReader(raw))
			if err != nil {
				t.Fatalf("%s/%s: standard parser rejected the message: %v", lang, tc.name, err)
			}
			mediaType, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
			if err != nil || mediaType != "multipart/alternative" {
				t.Fatalf("%s/%s: top content type %q (%v)", lang, tc.name, mediaType, err)
			}
			alt := multipart.NewReader(parsed.Body, params["boundary"])

			plain, err := alt.NextPart()
			if err != nil {
				t.Fatalf("%s/%s: plain part: %v", lang, tc.name, err)
			}
			if mt, _, _ := mime.ParseMediaType(plain.Header.Get("Content-Type")); mt != "text/plain" {
				t.Fatalf("%s/%s: first alternative part is %q", lang, tc.name, mt)
			}
			if got := string(decodePart(t, mustReadAll(t, plain))); got != text {
				t.Errorf("%s/%s: plain text alternative changed", lang, tc.name)
			}

			relatedPart, err := alt.NextPart()
			if err != nil {
				t.Fatalf("%s/%s: related part: %v", lang, tc.name, err)
			}
			mt, relParams, err := mime.ParseMediaType(relatedPart.Header.Get("Content-Type"))
			if err != nil || mt != "multipart/related" {
				t.Fatalf("%s/%s: second alternative part is %q (%v), want multipart/related", lang, tc.name, mt, err)
			}
			related := multipart.NewReader(relatedPart, relParams["boundary"])

			htmlPart, err := related.NextPart()
			if err != nil {
				t.Fatalf("%s/%s: html related part: %v", lang, tc.name, err)
			}
			if mt, _, _ := mime.ParseMediaType(htmlPart.Header.Get("Content-Type")); mt != "text/html" {
				t.Fatalf("%s/%s: first related part is %q", lang, tc.name, mt)
			}
			if got := string(decodePart(t, mustReadAll(t, htmlPart))); got != html {
				t.Errorf("%s/%s: HTML alternative changed", lang, tc.name)
			}

			logoPart, err := related.NextPart()
			if err != nil {
				t.Fatalf("%s/%s: logo related part: %v", lang, tc.name, err)
			}
			if mt, _, _ := mime.ParseMediaType(logoPart.Header.Get("Content-Type")); mt != "image/png" {
				t.Fatalf("%s/%s: second related part is %q", lang, tc.name, mt)
			}
			contentID := logoPart.Header.Get("Content-ID")
			if contentID != "<"+MailLogoContentID+">" {
				t.Fatalf("%s/%s: Content-ID %q does not match HTML cid:%s", lang, tc.name, contentID, MailLogoContentID)
			}
			if !strings.Contains(html, `src="cid:`+strings.Trim(contentID, "<>")+`"`) {
				t.Errorf("%s/%s: HTML does not reference the part Content-ID", lang, tc.name)
			}
			if disposition := logoPart.Header.Get("Content-Disposition"); !strings.Contains(disposition, "inline") || !strings.Contains(disposition, MailLogoFilename) {
				t.Errorf("%s/%s: Content-Disposition %q", lang, tc.name, disposition)
			}
			logo := decodePart(t, mustReadAll(t, logoPart))
			if !bytes.Equal(logo, logoPNG()) {
				t.Errorf("%s/%s: inline logo bytes differ from embedded PNG", lang, tc.name)
			}
			cfg, err := pngConfig(logo)
			if err != nil || cfg.Width != 64 || cfg.Height != 64 {
				t.Errorf("%s/%s: inline logo is not the 2x PNG: %v %+v", lang, tc.name, err, cfg)
			}
			if len(logo) > 10*1024 {
				t.Errorf("%s/%s: inline logo is %d bytes", lang, tc.name, len(logo))
			}
			if rest, err := related.NextPart(); err != io.EOF {
				if err == nil {
					rest.Close()
				}
				t.Errorf("%s/%s: more than one related part: %v", lang, tc.name, err)
			}
			if rest, err := alt.NextPart(); err != io.EOF {
				if err == nil {
					rest.Close()
				}
				t.Errorf("%s/%s: more than two alternative parts: %v", lang, tc.name, err)
			}
		}
	}
}

func TestSMTMMessageWithoutLogoStaysPlainAlternative(t *testing.T) {
	raw, err := buildSMTPMessage(testMessage(), "ZeroStack <no-reply@example.com>", "admin@example.com", time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := mail.ReadMessage(bytes.NewReader(undot(t, raw)))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(parsed.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	alt := multipart.NewReader(parsed.Body, params["boundary"])
	for _, want := range []string{"text/plain", "text/html"} {
		part, err := alt.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		if mt, _, _ := mime.ParseMediaType(part.Header.Get("Content-Type")); mt != want {
			t.Fatalf("alternative part is %q, want %q", mt, want)
		}
	}
	if rest, err := alt.NextPart(); err != io.EOF {
		if err == nil {
			rest.Close()
		}
		t.Fatalf("unexpected extra alternative part: %v", err)
	}
	if strings.Contains(string(raw), "multipart/related") {
		t.Fatal("message without the logo marker got a related attachment")
	}
}

func mustReadAll(t *testing.T, r io.Reader) []byte {
	t.Helper()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEveryMailSenderUsesTheSharedTemplates(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	senders := 0
	err = filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, "internal/mail/") || strings.HasPrefix(rel, "internal/i18n/") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := string(b)
		if !strings.Contains(src, `"github.com/badursun/zerostack-hosting-panel/internal/mail"`) {
			return nil
		}
		lower := strings.ToLower(src)
		if strings.Contains(lower, "<!doctype html") || strings.Contains(lower, "<html") {
			t.Errorf("%s builds an e-mail body outside the shared mail templates", rel)
		}
		if strings.Contains(src, "mail.Message{") || strings.Contains(src, ".SendNow(") {
			senders++
			if !strings.Contains(src, "mail.RenderTemplate(") {
				t.Errorf("%s sends mail without mail.RenderTemplate (shared layout)", rel)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if senders < 3 {
		t.Fatalf("expected the known mail senders (delivery, quarantine report, health daily), found %d", senders)
	}
}
