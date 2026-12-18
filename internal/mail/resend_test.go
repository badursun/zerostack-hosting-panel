package mail

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func resendProvider(t *testing.T, url string) *ResendProvider {
	t.Helper()
	return &ResendProvider{
		cfg:     ResendConfig{From: "ZeroStack <no-reply@example.com>", APIKey: "re_test_secret_key_1234"},
		BaseURL: url,
	}
}

func TestResendAcceptedSendsIdempotencyKey(t *testing.T) {
	var gotKey, gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/emails" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		gotKey = r.Header.Get("Idempotency-Key")
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"re_abc123"}`))
	}))
	defer srv.Close()
	p := resendProvider(t, srv.URL)
	res, err := p.Send(context.Background(), testMessage(), "message-key-1")
	if err != nil || res.Outcome != Accepted || res.ProviderMessageID != "re_abc123" {
		t.Fatalf("result %+v err %v", res, err)
	}
	if gotKey != "message-key-1" {
		t.Fatalf("idempotency key %q", gotKey)
	}
	if gotAuth != "Bearer re_test_secret_key_1234" {
		t.Fatalf("authorization header %q", gotAuth)
	}
	to, _ := gotBody["to"].([]any)
	if len(to) != 1 || to[0] != "admin@example.com" || gotBody["subject"] != "Example expires in 7 days" {
		t.Fatalf("body: %+v", gotBody)
	}
	if _, ok := gotBody["html"]; !ok {
		t.Fatalf("html part missing: %+v", gotBody)
	}
}

func TestResendClassification(t *testing.T) {
	cases := []struct {
		status  int
		outcome Outcome
		fault   bool
	}{
		{http.StatusTooManyRequests, Transient, false},
		{http.StatusInternalServerError, Transient, false},
		{http.StatusUnauthorized, Rejected, true},
		{http.StatusPaymentRequired, Rejected, true},
		{http.StatusForbidden, Rejected, true},
		{http.StatusUnprocessableEntity, Rejected, false},
		{http.StatusBadRequest, Rejected, false},
	}
	for _, tc := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"message":"error"}`))
		}))
		p := resendProvider(t, srv.URL)
		res, _ := p.Send(context.Background(), testMessage(), "k")
		srv.Close()
		if res.Outcome != tc.outcome || res.ProviderFault != tc.fault {
			t.Errorf("status %d: got %+v, want %s fault=%v", tc.status, res, tc.outcome, tc.fault)
		}
		if !strings.Contains(res.Error, "HTTP") {
			t.Errorf("status %d: error text %q", tc.status, res.Error)
		}
	}
}

func TestResendTimeoutAfterRequestWriteIsUnknown(t *testing.T) {
	var hits atomic.Int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		// Read the request but answer too late: the request was written, the response is lost.
		_, _ = io.Copy(io.Discard, r.Body)
		<-release
	}))
	defer srv.Close()
	defer close(release)
	p := resendProvider(t, srv.URL)
	p.Timeout = 200 * time.Millisecond
	res, _ := p.Send(context.Background(), testMessage(), "k")
	if res.Outcome != Unknown || !strings.Contains(res.Error, "no response after request was sent") {
		t.Fatalf("got %+v", res)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestResendDoesNotFollowRedirectToAnotherHost(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		otherHits.Add(1)
		_, _ = w.Write([]byte(`{"id":"leaked"}`))
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/emails", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	p := resendProvider(t, srv.URL)
	res, _ := p.Send(context.Background(), testMessage(), "k")
	if res.Outcome == Accepted || otherHits.Load() != 0 {
		t.Fatalf("redirect followed: %+v hits=%d", res, otherHits.Load())
	}
}

func TestResendInvalidRecipientRefusedBeforeRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()
	m := testMessage()
	m.To = "bad\r\nBcc: evil@example.com"
	p := resendProvider(t, srv.URL)
	res, _ := p.Send(context.Background(), m, "k")
	if res.Outcome != Rejected || hits.Load() != 0 {
		t.Fatalf("got %+v hits=%d", res, hits.Load())
	}
}

func TestResendConflictIsFlaggedForTheService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"message":"idempotency key conflict"}`))
	}))
	defer srv.Close()
	p := resendProvider(t, srv.URL)
	res, _ := p.Send(context.Background(), testMessage(), "k")
	if !res.Conflict || res.Outcome != Transient {
		t.Fatalf("got %+v", res)
	}
}
