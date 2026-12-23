package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
)

func TestControlStartsWhenFormsDatabaseIsNewer(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := t.TempDir()
	st, err := forms.Open(ctx, FormsDBPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.W.ExecContext(ctx, `INSERT INTO form_schema_migrations (version, name, checksum, applied_at) VALUES (99, 'future', 'x', ?)`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	st.Close()

	e := newEnvWith(t, func(c *config.Config) {
		c.DataDir = dir
	})
	// Panel still answers.
	if rec := e.do(req{method: "GET", path: "/api/session"}); rec.Code != 200 {
		t.Fatalf("panel with newer forms.db: %d %s", rec.Code, rec.Body.String())
	}
	// The forms listener answers 503 with the public error page.
	hreq := httptest.NewRequest(http.MethodGet, "https://site.example.com/_zerostack/form/token", nil)
	hreq.Host = "site.example.com"
	hreq.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	e.s.forms.Handler().ServeHTTP(rec, hreq)
	if rec.Code != http.StatusServiceUnavailable || errCode(t, rec) != "form.unavailable" {
		t.Fatalf("forms listener when unavailable: %d %s", rec.Code, rec.Body.String())
	}
	if e.s.forms.Unavailable() == nil {
		t.Fatal("unavailable reason is not exposed to the panel")
	}
	cookie, _ := e.login()
	rec = e.do(req{method: "GET", path: "/api/forms/summary", cookie: cookie})
	if rec.Code != http.StatusServiceUnavailable || errCode(t, rec) != "forms.unavailable" {
		t.Fatalf("panel unavailable answer: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "reason") || strings.Contains(rec.Body.String(), "schema version") {
		t.Fatalf("panel response exposes the internal reason: %s", rec.Body.String())
	}
	if !strings.Contains(e.logs.String(), "schema version") {
		t.Fatalf("the unavailable reason is not in the log: %s", e.logs.String())
	}
}
