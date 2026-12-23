package control

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
)

// holdRequest is a ZIP create that asks for the browser-test hold.
func holdRequest(t *testing.T, ctx context.Context, cookie *http.Cookie, csrf, domain, progressID string) *http.Request {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range map[string]string{"name": "Hold", "domain": domain, "expires_on": "2030-01-01"} {
		_ = mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("file", "site.zip")
	_, _ = fw.Write(zipBytes(t, map[string]string{"index.html": "x", "a.txt": "y", "b.txt": "z"}))
	_ = mw.Close()
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/sites", &body)
	r.Host = panelHost
	r.Header.Set("Content-Type", mw.FormDataContentType())
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("X-Progress-Id", progressID)
	r.Header.Set(testOnlyHoldHeader, "publish")
	r.AddCookie(cookie)
	return r
}

func TestTestHoldHeaderIsIgnoredWithoutTestHolds(t *testing.T) {
	old := testOnlyHoldLimit
	testOnlyHoldLimit = time.Minute
	t.Cleanup(func() { testOnlyHoldLimit = old })
	e := newEnv(t)
	cookie, csrf := e.login()
	rec := httptest.NewRecorder()
	start := time.Now()
	e.h.ServeHTTP(rec, holdRequest(t, context.Background(), cookie, csrf, "no-hold.example.com", "no-hold"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("create with the hold header and no test holds: %d %s", rec.Code, rec.Body.String())
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("create waited %v although test holds are off", d)
	}
}

// Configuration allows TestHolds only in development mode (internal/config); here only the hold is set.
func TestTestHoldKeepsPublishingUntilTheClientLeaves(t *testing.T) {
	e := newEnvWith(t, func(c *config.Config) { c.TestHolds = true })
	cookie, csrf := e.login()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rec := httptest.NewRecorder()
	served := make(chan struct{})
	go func() {
		defer close(served)
		e.h.ServeHTTP(rec, holdRequest(t, ctx, cookie, csrf, "held.example.com", "held"))
	}()
	// The request stops after its first stored file and stays there.
	deadline := time.Now().Add(5 * time.Second)
	for {
		if v, ok := e.s.progress.get("held"); ok && v.Done >= 1 && v.Running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("publish did not reach the hold")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case <-served:
		t.Fatalf("publish finished while held: %d %s", rec.Code, rec.Body.String())
	case <-time.After(300 * time.Millisecond):
	}
	// The client leaves during publishing: nothing is created.
	cancel()
	select {
	case <-served:
	case <-time.After(5 * time.Second):
		t.Fatal("held publish did not end after the client left")
	}
	list := e.do(req{method: "GET", path: "/api/sites", cookie: cookie})
	if bytes.Contains(list.Body.Bytes(), []byte("held.example.com")) {
		t.Fatalf("a cancelled held publish left a site: %s", list.Body.String())
	}
}

func TestTestHoldEndsByItself(t *testing.T) {
	old := testOnlyHoldLimit
	testOnlyHoldLimit = 200 * time.Millisecond
	t.Cleanup(func() { testOnlyHoldLimit = old })
	e := newEnvWith(t, func(c *config.Config) { c.TestHolds = true })
	cookie, csrf := e.login()
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, holdRequest(t, context.Background(), cookie, csrf, "limit.example.com", "limit"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("a hold past its limit must let the publish finish: %d %s", rec.Code, rec.Body.String())
	}
}
