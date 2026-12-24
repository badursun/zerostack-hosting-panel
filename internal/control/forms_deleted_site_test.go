package control

import (
	"context"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/forms"
)

// D11: deleting a site removes its form messages and its Turnstile secret at once.
func TestDeletingASiteRemovesItsFormData(t *testing.T) {
	t.Parallel() // its own panel; only the sequential tests change package state
	e := newEnv(t)
	cookie, csrf := e.login()
	id := e.createSite(cookie, csrf, "Gone", "gone.example.com")
	keep := e.createSite(cookie, csrf, "Kept", "kept.example.com")
	ctx := context.Background()
	for _, site := range []string{id, keep} {
		if _, err := e.s.forms.Store().W.ExecContext(ctx, `INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash)
			VALUES (?, ?, 'sent', x'01', 1, 'ip')`, site, time.Now().UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if err := e.s.secrets.Set(ctx, forms.TurnstileSecretName(site), "secret"); err != nil {
			t.Fatal(err)
		}
	}
	if rec := e.do(req{method: "POST", path: "/api/sites/" + id + "/state", cookie: cookie, csrf: csrf, origin: origin, body: `{"state":"suspended"}`}); rec.Code != 200 {
		t.Fatalf("suspend: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/sites/" + id, cookie: cookie, csrf: csrf, origin: origin, body: `{"confirm":"Gone"}`}); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	count := func(site string) int {
		var n int
		if err := e.s.forms.Store().R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ?`, site).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(id) != 0 || count(keep) != 1 {
		t.Fatalf("messages: deleted site %d, other site %d", count(id), count(keep))
	}
	if _, err := e.s.secrets.Get(ctx, forms.TurnstileSecretName(id)); err == nil {
		t.Fatal("deleted site kept its Turnstile secret")
	}
	if _, err := e.s.secrets.Get(ctx, forms.TurnstileSecretName(keep)); err != nil {
		t.Fatal("the other site lost its Turnstile secret")
	}
}
