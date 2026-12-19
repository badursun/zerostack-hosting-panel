package forms

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// When Cloudflare itself fails, the message is kept; the visitor is not told that the check failed.
func TestTurnstileFailureAtCloudflareKeepsTheMessage(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	if err := f.box.Set(ctx, TurnstileSecretName(testSite), "secret"); err != nil {
		t.Fatal(err)
	}
	f.settings(`{"turnstile_site_key":"0xKEY"}`)
	answer := TurnstileAnswer{ErrorCodes: []string{"internal-error"}}
	f.svc.turnstile = func(context.Context, string, string) (TurnstileAnswer, error) { return answer, nil }
	send := func() int {
		tok := f.token(testSite)
		f.advance(5 * time.Minute)
		return f.do(http.MethodPost, pathForm, formBody("message", "hello", "_zs_token", tok, "cf-turnstile-response", "r"), nil).Code
	}
	if code := send(); code != http.StatusOK {
		t.Fatalf("answer %d", code)
	}
	if m := f.messages(); len(m) != 1 || m[0].State != StateQuarantine {
		t.Fatalf("messages %+v", m)
	}
	if p, _ := f.svc.TurnstileProblem(ctx, testSite); p != TurnstileProblemUnreachable {
		t.Errorf("problem %q", p)
	}
	answer = TurnstileAnswer{Success: true, Hostname: testHost}
	if code := send(); code != http.StatusOK {
		t.Fatalf("answer %d", code)
	}
	if p, _ := f.svc.TurnstileProblem(ctx, testSite); p != "" {
		t.Errorf("after a good answer: %q", p)
	}
	// A good answer for one domain says nothing about those the widget does not know.
	f.svc.SetTurnstileProblem(ctx, testSite, TurnstileProblemDomains)
	if code := send(); code != http.StatusOK {
		t.Fatalf("answer %d", code)
	}
	if p, _ := f.svc.TurnstileProblem(ctx, testSite); p != TurnstileProblemDomains {
		t.Errorf("the missing domains are forgotten: %q", p)
	}
}
