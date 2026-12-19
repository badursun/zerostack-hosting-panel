package mail

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestSendNowFallsBackWithSameKeyAndMultipleRecipients(t *testing.T) {
	resend := &fakeResend{handler: func(_ int, w http.ResponseWriter, _ *http.Request, _ resendRequest, _ string, _ []byte) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
	}}
	smtp := startFakeSMTP(t, nil)
	st := resendSettings()
	st.FallbackEnabled = true
	st.SMTP = SMTPConfig{Host: "127.0.0.1", Port: smtp.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"}
	e, _ := setupResendEnv(t, resend, st)
	res, err := e.svc.SendNow(context.Background(), Message{
		Key: "forms.key.1", FromName: "Site Name", ToAll: []string{"a@example.com", "b@example.com"},
		Subject: "Subject", Text: "plain", HTML: "<p>html</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Accepted || res.Provider != ProviderSMTP {
		t.Fatalf("result: %+v", res)
	}
	keys := resend.snapshotKeys()
	if len(keys) != 1 || keys[0] != "forms.key.1" {
		t.Fatalf("primary keys: %v", keys)
	}
	cmds := strings.Join(smtp.commandList(), "\n")
	if !strings.Contains(cmds, "RCPT TO:<a@example.com>") || !strings.Contains(cmds, "RCPT TO:<b@example.com>") {
		t.Fatalf("recipients not in one mail: %s", cmds)
	}
	smtp.mu.Lock()
	data := string(smtp.data)
	smtp.mu.Unlock()
	if !strings.Contains(data, "From:") || !strings.Contains(data, "Site Name") || !strings.Contains(data, "To: a@example.com, b@example.com") {
		t.Fatalf("headers: %q", data)
	}
}

func TestSendNowDoesNotFallBackOnUnknown(t *testing.T) {
	resend := &fakeResend{}
	smtp := startFakeSMTP(t, func(f *fakeSMTP) { f.dropAfterData = true })
	st := resendSettings()
	st.Primary = ProviderSMTP
	st.FallbackEnabled = true
	st.SMTP = SMTPConfig{Host: "127.0.0.1", Port: smtp.port(), TLS: TLSNone, From: "ZeroStack <no-reply@example.com>"}
	st.Resend = ResendConfig{From: "ZeroStack <no-reply@example.com>", APIKey: "re_test_key_123456"}
	e, _ := setupResendEnv(t, resend, st)
	res, err := e.svc.SendNow(context.Background(), Message{
		Key: "forms.key.2", To: "a@example.com", Subject: "Subject", Text: "plain", HTML: "<p>html</p>",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != Unknown || res.Provider != ProviderSMTP {
		t.Fatalf("result: %+v", res)
	}
	if resend.count() != 0 {
		t.Fatalf("fallback called after unknown outcome: hits=%d", resend.count())
	}
}
