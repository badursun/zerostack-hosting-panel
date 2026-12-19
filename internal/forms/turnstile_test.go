package forms

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTurnstileHostnameAcceptsAnySiteDomain(t *testing.T) {
	f := newFx(t)
	f.writeManifest(map[string]string{testHost: testSite, "www.site.example.com": testSite})
	f.settings(`{"turnstile_site_key":"0x4AAA"}`)
	if err := f.box.Set(context.Background(), TurnstileSecretName(testSite), "secret"); err != nil {
		t.Fatal(err)
	}
	f.svc.turnstile = func(ctx context.Context, secret, response string) (TurnstileAnswer, error) {
		return TurnstileAnswer{Success: true, Hostname: "WWW.site.example.com"}, nil
	}
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "hello", "_zs_token", tok, "cf-turnstile-response", "resp"), nil)
	if rec.Code != 200 {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].State != StateWaiting {
		t.Fatalf("www hostname rejected: %+v", msgs)
	}
}

func TestTurnstileInvalidSecretQuarantinesWarnsAndClears(t *testing.T) {
	f := newFx(t)
	f.settings(`{"turnstile_site_key":"0x4AAA"}`)
	if err := f.box.Set(context.Background(), TurnstileSecretName(testSite), "wrong-secret"); err != nil {
		t.Fatal(err)
	}
	f.svc.turnstile = func(ctx context.Context, secret, response string) (TurnstileAnswer, error) {
		return TurnstileAnswer{Success: false, ErrorCodes: []string{"invalid-input-secret"}}, nil
	}
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "held", "_zs_token", tok, "cf-turnstile-response", "resp"), nil)
	if rec.Code != 200 {
		t.Fatalf("wrong secret should hold message, got %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].State != StateQuarantine || msgs[0].Reason != "turnstile_unavailable" {
		t.Fatalf("held message: %+v", msgs)
	}
	problem, err := f.svc.TurnstileProblem(context.Background(), testSite)
	if err != nil || problem != TurnstileProblemInvalidSecret {
		t.Fatalf("problem = %q, %v", problem, err)
	}
	// A good answer clears the warning.
	f.svc.turnstile = func(ctx context.Context, secret, response string) (TurnstileAnswer, error) {
		return TurnstileAnswer{Success: true, Hostname: testHost}, nil
	}
	tok = f.token(testSite)
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "ok", "_zs_token", tok, "cf-turnstile-response", "resp"), func(r *http.Request) {
		r.RemoteAddr = "203.0.113.70:1"
	})
	if rec.Code != 200 {
		t.Fatalf("good answer: %d %s", rec.Code, rec.Body.String())
	}
	if problem, _ = f.svc.TurnstileProblem(context.Background(), testSite); problem != "" {
		t.Fatalf("problem not cleared: %q", problem)
	}
}

func TestTurnstileMissingSecretWarnsAndSavingSecretClears(t *testing.T) {
	f := newFx(t)
	f.settings(`{"turnstile_site_key":"0x4AAA"}`)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "x", "cf-turnstile-response", "resp"), nil)
	if rec.Code != 200 {
		t.Fatalf("missing secret: %d %s", rec.Code, rec.Body.String())
	}
	if problem, _ := f.svc.TurnstileProblem(context.Background(), testSite); problem != TurnstileProblemMissingSecret {
		t.Fatalf("problem = %q", problem)
	}
	// Saving a new secret clears the warning.
	info, err := f.svc.SiteByID(context.Background(), testSite)
	if err != nil {
		t.Fatal(err)
	}
	secret := "right-secret"
	if _, err := f.svc.UpdateSiteForms(context.Background(), testSite, nil, &info.Settings, &secret); err != nil {
		t.Fatal(err)
	}
	if problem, _ := f.svc.TurnstileProblem(context.Background(), testSite); problem != "" {
		t.Fatalf("problem after save: %q", problem)
	}
}

func TestVerifyTurnstileSecret(t *testing.T) {
	f := newFx(t)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		if r.PostForm.Get("secret") == "bad" {
			_, _ = io.WriteString(w, `{"success":false,"error-codes":["invalid-input-secret"]}`)
			return
		}
		// A valid secret with a dummy response fails only the response check.
		_, _ = io.WriteString(w, `{"success":false,"error-codes":["invalid-input-response"]}`)
	}))
	defer ts.Close()
	f.svc.SetTurnstileURL(ts.URL)
	ctx := context.Background()
	if err := f.svc.VerifyTurnstileSecret(ctx, "bad"); !errors.Is(err, ErrTurnstileSecretInvalid) {
		t.Fatalf("bad secret: %v", err)
	}
	if err := f.svc.VerifyTurnstileSecret(ctx, "good"); err != nil {
		t.Fatalf("good secret: %v", err)
	}
	if err := f.svc.VerifyTurnstileSecret(ctx, ""); !errors.Is(err, ErrTurnstileSecretInvalid) {
		t.Fatalf("empty secret: %v", err)
	}
	f.svc.SetTurnstileURL("http://127.0.0.1:1/siteverify")
	if err := f.svc.VerifyTurnstileSecret(ctx, "good"); !errors.Is(err, ErrTurnstileUnreachable) {
		t.Fatalf("unreachable: %v", err)
	}
}
