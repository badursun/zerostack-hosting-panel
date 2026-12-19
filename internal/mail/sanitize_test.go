package mail

import (
	"strings"
	"testing"
)

func TestSanitizeDetailHidesAddressesAndSecrets(t *testing.T) {
	raw := "greeting: read tcp 127.0.0.1:49562->10.0.0.5:2525: i/o timeout; AUTH PLAIN dXNlcjpwYXNz user@example.com"
	got := SanitizeDetail(raw, "user", "10.0.0.5", "smtp.internal")
	for _, leak := range []string{"127.0.0.1", "10.0.0.5", "49562", "2525", "user", "dXNlcjpwYXNz"} {
		if strings.Contains(got, leak) {
			t.Fatalf("detail leaked %q: %s", leak, got)
		}
	}
	if !strings.Contains(got, "i/o timeout") {
		t.Fatalf("detail lost the technical reason: %s", got)
	}
	if !strings.Contains(got, "[redacted]") {
		t.Fatalf("secret keyword not redacted: %s", got)
	}
}

func TestSanitizeDetailRedactsShortHostsAndUsernames(t *testing.T) {
	got := SanitizeDetail("connect: dial tcp: lookup mx1: no such host; user ab; AUTH LOGIN Zm9v", "MX1", "ab")
	for _, leak := range []string{"mx1", "MX1", "ab", "Zm9v"} {
		if strings.Contains(got, leak) {
			t.Fatalf("short detail leaked %q: %s", leak, got)
		}
	}
	if got := SanitizeDetail("lookup mx: no such host", "mx"); strings.Contains(strings.ToLower(got), "mx") {
		t.Fatalf("two-letter host leaked: %s", got)
	}
	if got := SanitizeDetail("lookup lab: no such host", "ab"); strings.Contains(got, "[redacted]") {
		t.Fatalf("redacted inside a word: %s", got)
	}
	for _, raw := range []string{"İsma: lookup mx1 failed", "x İ y mx1 z"} {
		if got := SanitizeDetail(raw, "mx1"); strings.Contains(got, "mx1") {
			t.Fatalf("redaction misaligned after Unicode case folding: %s", got)
		}
	}
}

func TestClassifySendTest(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		res      Result
		want     string
	}{
		{"accepted", ProviderSMTP, Result{Outcome: Accepted}, ""},
		{"unknown", ProviderSMTP, Result{Outcome: Unknown, Error: "no reply after message data: EOF"}, "unknown"},
		{"connect refused", ProviderSMTP, Result{Outcome: Transient, Error: "connect: dial tcp 127.0.0.1:25: connect: connection refused"}, "unreachable"},
		{"greeting timeout", ProviderSMTP, Result{Outcome: Transient, Error: "greeting: read tcp 127.0.0.1:49562->127.0.0.1:18726: i/o timeout"}, "timeout"},
		{"auth", ProviderSMTP, Result{Outcome: Rejected, Error: "AUTH: 535 authentication failed"}, "auth"},
		{"recipient", ProviderSMTP, Result{Outcome: Rejected, Error: "RCPT TO: 550 mailbox unavailable"}, "recipient"},
		{"message rejected", ProviderSMTP, Result{Outcome: Rejected, Error: "message: 550 blocked"}, "rejected"},
		{"resend auth", ProviderResend, Result{Outcome: Rejected, Error: "HTTP 401: invalid api key"}, "auth"},
		{"resend recipient", ProviderResend, Result{Outcome: Rejected, Error: "HTTP 422: invalid recipient"}, "recipient"},
		{"resend rate limited", ProviderResend, Result{Outcome: Transient, Error: "HTTP 429: rate limited"}, "transient"},
		{"resend server error", ProviderResend, Result{Outcome: Transient, Error: "HTTP 500: internal error"}, "transient"},
		{"resend request timeout", ProviderResend, Result{Outcome: Unknown, Error: "no response after request was sent: context deadline exceeded"}, "unknown"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := classifySendTest(c.provider, c.res); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}
