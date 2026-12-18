//go:build integration

package mail

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"testing"
	"time"
)

// TestRealSMTP sends through a real local SMTP server (for example Mailpit, which also shows
// the messages): ZEROSTACK_TEST_SMTP=127.0.0.1:1025. Nothing leaves the machine.
func TestRealSMTP(t *testing.T) {
	addr := os.Getenv("ZEROSTACK_TEST_SMTP")
	if addr == "" {
		t.Skip("ZEROSTACK_TEST_SMTP is not set")
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	ctx := context.Background()
	smtp := SMTPConfig{Host: host, Port: port, TLS: TLSNone, From: "ZeroStack <noreply@example.com>"}

	// Every template in every language, to look at.
	p := NewSMTPProvider(smtp)
	for _, lang := range []string{"en", "tr"} {
		for _, c := range goldenCases() {
			subject, text, html, err := RenderTemplate(lang, c.name, c.data(lang))
			if err != nil {
				t.Fatal(err)
			}
			key := "itest." + lang + "." + c.name
			res, err := p.Send(ctx, Message{Key: key, MessageID: "<" + key + "@example.com>", From: smtp.From, To: "templates@example.com",
				Subject: subject, Text: text, HTML: html, Helo: "panel.example.com"}, key)
			if err != nil || res.Outcome != Accepted {
				t.Fatalf("%s/%s: %+v %v", lang, c.name, res, err)
			}
		}
	}

	// The whole way: plan, queue, primary provider refuses, secondary delivers. Planning and
	// running the queue again sends nothing more.
	refused := 0
	resend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		refused++
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer resend.Close()
	e := newTestEnv(t)
	e.svc.resendBaseURL = resend.URL
	e.saveSettings(Settings{Primary: ProviderResend, FallbackEnabled: true, Recipients: []string{"queue@example.com"}, Language: "tr",
		SMTP: smtp, Resend: ResendConfig{From: smtp.From, APIKey: "re_test_key"}})
	e.now = time.Now()
	e.addSite("s_1", "Örnek Çiçekçilik", "cicek.example.com", e.now.AddDate(0, 0, 7).UTC().Format(time.DateOnly))
	for range 3 {
		if err := e.svc.RunReminders(ctx, nil); err != nil {
			t.Fatal(err)
		}
		for range 5 {
			if err := e.jobs.RunOnce(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	id := e.latestMessageID()
	if a := e.attempts(id); e.messageState(id) != "sent" || refused != 1 || len(a) != 2 || a[1].Provider != ProviderSMTP {
		t.Fatalf("state=%s refused=%d attempts=%+v", e.messageState(id), refused, a)
	}
}
