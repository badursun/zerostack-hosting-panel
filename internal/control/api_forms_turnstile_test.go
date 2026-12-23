package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/cloudflare"
	"github.com/badursun/zerostack-hosting-panel/internal/forms"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

type fakeTurnstileWidget struct {
	Sitekey string   `json:"sitekey"`
	Secret  string   `json:"secret,omitempty"`
	Name    string   `json:"name"`
	Mode    string   `json:"mode"`
	Domains []string `json:"domains"`
}

type turnstileUpdate struct {
	sitekey string
	name    string
	domains []string
}

type fakeTurnstileCF struct {
	mu                 sync.Mutex
	widgets            map[string]fakeTurnstileWidget
	order              []string
	next               int
	creates            int
	rotates            int
	updates            []turnstileUpdate
	deny               bool
	zones              []map[string]any
	account            string
	secret             string
	onCreate           func(name string)
	dropCreateResponse bool
	failCreateStatus   int
	omitGetSecret      bool
}

func newFakeTurnstileCF(t *testing.T) (*fakeTurnstileCF, *httptest.Server) {
	f := &fakeTurnstileCF{
		widgets: map[string]fakeTurnstileWidget{},
		account: "acc-1",
		secret:  "widget-secret-very-private",
		zones: []map[string]any{{
			"id": "z1", "name": "example.com", "status": "active",
			"account": map[string]any{"id": "acc-1", "name": "Account"},
		}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := func(status int, result any, errors []map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			env := map[string]any{"success": status >= 200 && status < 300, "result": result, "errors": errors}
			if result != nil && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/widgets") {
				var n int
				f.mu.Lock()
				n = len(f.widgets)
				f.mu.Unlock()
				env["result_info"] = map[string]any{"page": 1, "total_pages": 1, "count": n}
			}
			_ = json.NewEncoder(w).Encode(env)
		}
		fail := func(status, code int, msg string) {
			write(status, nil, []map[string]any{{"code": code, "message": msg}})
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/zones":
			write(200, f.zones, nil)
		case strings.HasPrefix(r.URL.Path, "/accounts/") && strings.Contains(r.URL.Path, "/challenges/widgets"):
			if f.deny {
				fail(403, 10000, "Authentication error")
				return
			}
			rest := strings.TrimPrefix(r.URL.Path, "/accounts/")
			parts := strings.Split(rest, "/")
			if len(parts) < 3 || parts[1] != "challenges" || parts[2] != "widgets" {
				fail(404, 7003, "not found")
				return
			}
			if len(parts) == 3 {
				switch r.Method {
				case http.MethodGet:
					f.mu.Lock()
					list := []fakeTurnstileWidget{}
					for _, k := range f.order {
						wv := f.widgets[k]
						wv.Secret = ""
						list = append(list, wv)
					}
					f.mu.Unlock()
					write(200, list, nil)
				case http.MethodPost:
					var body struct {
						Name    string   `json:"name"`
						Domains []string `json:"domains"`
						Mode    string   `json:"mode"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					if body.Name == "" || len(body.Domains) == 0 || body.Mode != "managed" {
						fail(400, 9005, "missing field")
						return
					}
					f.mu.Lock()
					failStatus := f.failCreateStatus
					f.mu.Unlock()
					if failStatus != 0 {
						fail(failStatus, 9005, "create refused")
						return
					}
					f.mu.Lock()
					f.next++
					key := fmt.Sprintf("0xNEW%d", f.next)
					wv := fakeTurnstileWidget{Sitekey: key, Secret: fmt.Sprintf("%s-%d", f.secret, f.next), Name: body.Name, Mode: body.Mode, Domains: append([]string(nil), body.Domains...)}
					f.widgets[key] = wv
					f.order = append(f.order, key)
					f.creates++
					hook := f.onCreate
					drop := f.dropCreateResponse
					f.mu.Unlock()
					if hook != nil {
						hook(body.Name)
					}
					if drop {
						fail(500, 10000, "answer lost")
						return
					}
					write(200, wv, nil)
				default:
					fail(405, 10000, "method")
				}
				return
			}
			key := parts[3]
			f.mu.Lock()
			if len(parts) == 5 && parts[4] == "rotate_secret" && r.Method == http.MethodPost {
				if wv, ok := f.widgets[key]; ok {
					f.next++
					wv.Secret = fmt.Sprintf("%s-rot-%d", f.secret, f.next)
					f.widgets[key] = wv
					f.rotates++
					f.mu.Unlock()
					write(200, wv, nil)
					return
				}
				f.mu.Unlock()
				fail(404, 7003, "not found")
				return
			}
			if wv, ok := f.widgets[key]; ok {
				switch r.Method {
				case http.MethodGet:
					if f.omitGetSecret {
						wv.Secret = ""
					}
					f.mu.Unlock()
					write(200, wv, nil)
					return
				case http.MethodPut:
					var body struct {
						Name    string   `json:"name"`
						Domains []string `json:"domains"`
						Mode    string   `json:"mode"`
					}
					_ = json.NewDecoder(r.Body).Decode(&body)
					if len(body.Domains) == 0 {
						f.mu.Unlock()
						fail(400, 9005, "a widget needs a domain")
						return
					}
					wv.Name, wv.Domains, wv.Mode = body.Name, append([]string(nil), body.Domains...), body.Mode
					f.widgets[key] = wv
					f.updates = append(f.updates, turnstileUpdate{sitekey: key, name: body.Name, domains: append([]string(nil), body.Domains...)})
					f.mu.Unlock()
					write(200, wv, nil)
					return
				case http.MethodDelete:
					delete(f.widgets, key)
					f.order = slicesDelete(f.order, key)
					f.mu.Unlock()
					write(200, map[string]any{"sitekey": key}, nil)
					return
				}
			}
			f.mu.Unlock()
			fail(404, 7003, "not found")
		default:
			fail(404, 7000, "not found")
		}
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func slicesDelete(list []string, key string) []string {
	out := list[:0]
	for _, x := range list {
		if x != key {
			out = append(out, x)
		}
	}
	return out
}

func (f *fakeTurnstileCF) addWidget(w fakeTurnstileWidget) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.widgets[w.Sitekey] = w
	f.order = append(f.order, w.Sitekey)
}

func (f *fakeTurnstileCF) widget(sitekey string) (fakeTurnstileWidget, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w, ok := f.widgets[sitekey]
	return w, ok
}

func (f *fakeTurnstileCF) updateCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.updates)
}

func setupCFAccount(t *testing.T, e *env, cfg string) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.s.db.W.ExecContext(ctx, `INSERT INTO cloudflare_accounts (id, label, token_id, created_at) VALUES ('cf_test', 'Test Cloudflare', 'tok_test', ?)`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := e.s.secrets.Set(ctx, cfTokenSecret("cf_test"), "tok_test"); err != nil {
		t.Fatal(err)
	}
	if cfg != "" {
		e.s.cf = cloudflare.NewClient(cfg, &http.Client{Timeout: 10 * time.Second})
	}
}

func TestFormsTurnstileSharedWidgetFlow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}
	site1 := createZipSite(t, e, cookie, csrf, "Site One", "one.example.com", map[string]string{"index.html": "<h1>one</h1>"})
	site2 := createZipSite(t, e, cookie, csrf, "Site Two", "two.example.com", map[string]string{"index.html": "<h1>two</h1>"})

	// Status before setup: connected account ready, no keys, no problem.
	rec := e.do(authed("GET", "/api/sites/"+site1+"/forms/turnstile", ""))
	if rec.Code != 200 {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
	var status struct {
		Domains    []string `json:"domains"`
		Enabled    bool     `json:"enabled"`
		SiteKey    string   `json:"site_key"`
		SecretSet  bool     `json:"secret_set"`
		Problem    string   `json:"problem"`
		Cloudflare struct {
			Configured bool   `json:"configured"`
			Ready      bool   `json:"ready"`
			AccountID  string `json:"account_id"`
		} `json:"cloudflare"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Cloudflare.Configured || !status.Cloudflare.Ready || status.Cloudflare.AccountID != "cf_test" || status.Enabled || status.SecretSet ||
		len(status.Domains) != 1 || status.Domains[0] != "one.example.com" {
		t.Fatalf("initial status: %s", rec.Body.String())
	}

	// Preview shows exactly what would change; apply needs the same confirm.
	rec = e.do(authed("POST", "/api/sites/"+site1+"/forms/turnstile/preview", `{}`))
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	var plan struct {
		Confirm      string   `json:"confirm"`
		Action       string   `json:"action"`
		WidgetName   string   `json:"widget_name"`
		NewWidget    bool     `json:"new_widget"`
		OldDomains   []string `json:"old_domains"`
		NewDomains   []string `json:"new_domains"`
		AddedDomains []string `json:"added_domains"`
		AccountLabel string   `json:"account_label"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Action != "create_widget" || !plan.NewWidget || plan.WidgetName != "ZeroStack 1" || plan.Confirm == "" ||
		len(plan.OldDomains) != 0 || len(plan.NewDomains) != 1 || plan.NewDomains[0] != "one.example.com" ||
		len(plan.AddedDomains) != 1 || plan.AccountLabel != "Test Cloudflare" {
		t.Fatalf("plan: %s", rec.Body.String())
	}
	if rec := e.do(authed("POST", "/api/sites/"+site1+"/forms/turnstile/apply", `{"confirm":"wrong"}`)); rec.Code != http.StatusConflict || errCode(t, rec) != "forms.turnstile_changed" {
		t.Fatalf("wrong confirm: %d %s", rec.Code, rec.Body.String())
	}
	if len(fake.widgets) != 0 {
		t.Fatal("apply with wrong confirm created a widget")
	}
	rec = e.do(authed("POST", "/api/sites/"+site1+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`))
	if rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Enabled || !status.SecretSet || status.SiteKey == "" || status.Problem != "" {
		t.Fatalf("status after apply: %s", rec.Body.String())
	}
	key1 := status.SiteKey
	widget1, exists := fake.widget(key1)
	if !exists || widgetLogicalName(widget1.Name) != "ZeroStack 1" || widgetMarker(widget1.Name) == "" ||
		len(widget1.Domains) != 1 || widget1.Domains[0] != "one.example.com" {
		t.Fatalf("created widget: %+v", widget1)
	}
	// Secret never appears in panel responses, audit or logs.
	secret1 := widget1.Secret
	if secret1 == "" {
		t.Fatal("fake widget has no secret")
	}
	if strings.Contains(rec.Body.String(), secret1) || strings.Contains(e.logs.String(), secret1) {
		t.Fatalf("secret leaked in response/log")
	}
	var auditLeak int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE ?`, "%"+secret1+"%").Scan(&auditLeak)
	if auditLeak != 0 {
		t.Fatal("secret leaked in audit")
	}
	var storedCipher []byte
	_ = e.s.db.R.QueryRow(`SELECT ciphertext FROM secrets WHERE name = ?`, "forms.turnstile."+site1).Scan(&storedCipher)
	if strings.Contains(string(storedCipher), secret1) || len(storedCipher) == 0 {
		t.Fatal("site secret is not encrypted")
	}
	rec = e.do(authed("GET", "/api/sites/"+site1+"/forms", ""))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"turnstile_site_key":"`+key1+`"`) || !strings.Contains(rec.Body.String(), `"turnstile_secret_set":true`) {
		t.Fatalf("forms view: %s", rec.Body.String())
	}
	rec = e.do(authed("GET", "/api/sites/"+site1+"/forms/turnstile", ""))
	if strings.Contains(rec.Body.String(), secret1) {
		t.Fatal("secret in status")
	}

	// A second site shares the same widget; preview shows the added domain.
	rec = e.do(authed("POST", "/api/sites/"+site2+"/forms/turnstile/preview", `{}`))
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Action != "update_widget" || plan.NewWidget || plan.WidgetName != "ZeroStack 1" || len(plan.NewDomains) != 2 || len(plan.AddedDomains) != 1 || plan.AddedDomains[0] != "two.example.com" {
		t.Fatalf("site2 plan: %s", rec.Body.String())
	}
	rec = e.do(authed("POST", "/api/sites/"+site2+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`))
	if rec.Code != 200 {
		t.Fatalf("site2 apply: %d %s", rec.Code, rec.Body.String())
	}
	var status2 struct {
		SiteKey string `json:"site_key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &status2)
	if status2.SiteKey != key1 {
		t.Fatalf("site2 key %q != %q", status2.SiteKey, key1)
	}
	widget1, _ = fake.widget(key1)
	if len(widget1.Domains) != 2 || widget1.Domains[0] != "one.example.com" || widget1.Domains[1] != "two.example.com" {
		t.Fatalf("shared widget domains: %v", widget1.Domains)
	}

	// Changing a site's domains updates the shared widget's domain list.
	rec = e.do(authed("PATCH", "/api/sites/"+site1, withVersion(`{"domains":[{"name":"one.example.com","primary":true},{"name":"www.one.example.com","primary":false},{"name":"uno.example.com","primary":false}]}`, "details_version", e.siteDetailsVersion(t, cookie, site1))))
	if rec.Code != 200 {
		t.Fatalf("patch domains: %d %s", rec.Code, rec.Body.String())
	}
	widget1, _ = fake.widget(key1)
	// www.one.example.com needs no place: its parent covers it.
	wantDomains := []string{"one.example.com", "two.example.com", "uno.example.com"}
	if strings.Join(widget1.Domains, ",") != strings.Join(wantDomains, ",") {
		t.Fatalf("widget after domain change: %v want %v", widget1.Domains, wantDomains)
	}

	// Turning Turnstile off keeps the secret and the place on the widget; nothing changes at Cloudflare.
	before := fake.updateCount()
	rec = e.do(authed("PUT", "/api/sites/"+site1+"/forms", withVersion(`{"settings":{"turnstile_site_key":""}}`, "version", e.formsVersion(t, cookie, site1))))
	if rec.Code != 200 {
		t.Fatalf("turn off: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"turnstile_secret_set":true`) || strings.Contains(rec.Body.String(), `"turnstile_site_key":"`+key1+`"`) {
		t.Fatalf("turn off settings: %s", rec.Body.String())
	}
	widget1, _ = fake.widget(key1)
	if strings.Join(widget1.Domains, ",") != strings.Join(wantDomains, ",") || fake.updateCount() != before {
		t.Fatalf("widget after turn off: %v", widget1.Domains)
	}

	// Deleting a site removes its domains from the widget and its assignment.
	if err := e.s.pub.SetState(context.Background(), site2, "suspended"); err != nil {
		t.Fatal(err)
	}
	if rec := e.do(authed("DELETE", "/api/sites/"+site2, `{"confirm":"Site Two"}`)); rec.Code != 200 {
		t.Fatalf("delete site2: %d %s", rec.Code, rec.Body.String())
	}
	widget1, _ = fake.widget(key1)
	if strings.Join(widget1.Domains, ",") != "one.example.com,uno.example.com" {
		t.Fatalf("widget after delete: %v", widget1.Domains)
	}
	var rawAssignments string
	_ = e.s.db.R.QueryRow(`SELECT value FROM settings WHERE key = ?`, formsTurnstileAssignmentsKey).Scan(&rawAssignments)
	if strings.Contains(rawAssignments, site2) {
		t.Fatalf("deleted site assignment kept: %s", rawAssignments)
	}

	// The last site takes keys of its own: the widget that nobody needs goes, an account has few.
	rec = e.do(authed("PUT", "/api/sites/"+site1+"/forms", withVersion(`{"settings":{"turnstile_site_key":"0xMANUAL","turnstile_secret":"manual-secret"}}`, "version", e.formsVersion(t, cookie, site1))))
	if rec.Code != 200 {
		t.Fatalf("manual keys: %d %s", rec.Code, rec.Body.String())
	}
	if _, exists := fake.widget(key1); exists {
		t.Fatal("the unused widget is still there")
	}
}

func TestWidgetNames(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ domains, want string }{
		{"www.example.com example.com", "example.com"},
		{"www.example.com shop.example.com", "shop.example.com www.example.com"},
		{"notexample.com example.com a.b.example.com", "example.com notexample.com"},
		{"b.example.com a.b.example.com x.a.b.example.com", "b.example.com"},
		{"", ""},
	} {
		if got := strings.Join(widgetNames(strings.Fields(c.domains)), " "); got != c.want {
			t.Errorf("%q needs %q, got %q", c.domains, c.want, got)
		}
	}
}

// Two installations on one Cloudflare account call their widgets the same. Each touches only its own.
func TestFormsTurnstileLeavesWidgetsOfAnotherInstallation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	fake.addWidget(fakeTurnstileWidget{Sitekey: "0xOTHER", Secret: "other", Name: "ZeroStack 1", Mode: "managed", Domains: []string{"shop.example.com"}})
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Mine", "mine.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	setUpTurnstile(t, e, cookie, csrf, site, "ZeroStack 2")
	if w, _ := fake.widget("0xOTHER"); len(w.Domains) != 1 || w.Domains[0] != "shop.example.com" || fake.updateCount() != 0 {
		t.Fatalf("widget of the other installation: %+v", w)
	}
}

func setUpTurnstile(t *testing.T, e *env, cookie *http.Cookie, csrf, site, widget string) {
	t.Helper()
	var plan struct {
		Confirm    string `json:"confirm"`
		WidgetName string `json:"widget_name"`
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil || plan.WidgetName != widget {
		t.Fatalf("plan: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
}

// Visitors on a domain that the widget does not know cannot send the form. The panel says so until it does.
func TestFormsTurnstileShowsDomainsThatCloudflareDoesNotKnow(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Site", "a.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	setUpTurnstile(t, e, cookie, csrf, site, "ZeroStack 1")
	problem := func() string {
		var v struct {
			Problem string `json:"turnstile_problem"`
		}
		rec := e.getJSON(cookie, "/api/sites/"+site+"/forms")
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Problem
	}
	if p := problem(); p != "" {
		t.Fatalf("at first: %q", p)
	}
	patch := func(domains string) {
		t.Helper()
		if rec := e.do(req{method: "PATCH", path: "/api/sites/" + site, cookie: cookie, csrf: csrf, origin: origin, body: withVersion(`{"domains":`+domains+`}`, "details_version", e.siteDetailsVersion(t, cookie, site))}); rec.Code != 200 {
			t.Fatalf("domains: %d %s", rec.Code, rec.Body.String())
		}
	}
	fake.deny = true
	patch(`[{"name":"a.example.com","primary":true},{"name":"b.example.com"}]`)
	if p := problem(); p != "domains" {
		t.Errorf("Cloudflare refused, the panel says %q", p)
	}
	fake.deny = false
	setUpTurnstile(t, e, cookie, csrf, site, "ZeroStack 1")
	if p := problem(); p != "" {
		t.Errorf("after setting it up again: %q", p)
	}
	// A place that is lost, as after deleting a site and restoring it from a backup.
	if err := e.s.saveTurnstileAssignments(context.Background(), map[string]formsTurnstileAssignment{}); err != nil {
		t.Fatal(err)
	}
	if p := problem(); p != "domains" {
		t.Errorf("without a place: %q", p)
	}
}

func TestFormsTurnstileLimitsAndNonZeroStackWidgetsUntouched(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	// Fill the account with 20 widgets that are not ZeroStack's: nothing may be touched or created.
	for i := 0; i < turnstileFreeWidgetLimit; i++ {
		fake.addWidget(fakeTurnstileWidget{
			Sitekey: fmt.Sprintf("0xFOREIGN%d", i), Secret: "foreign-secret", Name: fmt.Sprintf("My widget %d", i),
			Mode: "managed", Domains: []string{fmt.Sprintf("w%d.example.com", i)},
		})
	}
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}
	site := createZipSite(t, e, cookie, csrf, "Limit", "limit.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	rec := e.do(authed("POST", "/api/sites/"+site+"/forms/turnstile/preview", `{}`))
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "forms.turnstile_no_space" {
		t.Fatalf("no space: %d %s", rec.Code, rec.Body.String())
	}
	if fake.creates != 0 || fake.updateCount() != 0 {
		t.Fatalf("touched widgets when full: creates=%d updates=%d", fake.creates, fake.updateCount())
	}
	for _, w := range fake.widgets {
		if !strings.HasPrefix(w.Name, "My widget ") || w.Secret != "foreign-secret" {
			t.Fatalf("foreign widget changed: %+v", w)
		}
	}
	// A site with more than 10 domains cannot fit a widget; plan says why.
	e2 := newEnv(t)
	setupCFAccount(t, e2, srv.URL)
	cookie2, csrf2 := e2.login()
	authed2 := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie2, csrf: csrf2, origin: origin, body: body}
	}
	site2 := createZipSite(t, e2, cookie2, csrf2, "Many", "many.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	domains := `[{"name":"many.example.com","primary":true}`
	for i := 1; i <= 10; i++ {
		domains += fmt.Sprintf(`,{"name":"d%d.example.com","primary":false}`, i)
	}
	domains += `]`
	if rec := e2.do(authed2("PATCH", "/api/sites/"+site2, withVersion(`{"domains":`+domains+`}`, "details_version", e2.siteDetailsVersion(t, cookie2, site2)))); rec.Code != 200 {
		t.Fatalf("add domains: %d %s", rec.Code, rec.Body.String())
	}
	rec = e2.do(authed2("POST", "/api/sites/"+site2+"/forms/turnstile/preview", `{}`))
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "forms.turnstile_too_many_domains" {
		t.Fatalf("too many domains: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFormsTurnstileManualKeysTestAndWarning(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}
	site := createZipSite(t, e, cookie, csrf, "Manual", "manual.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	siteverify := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		secret := r.PostForm.Get("secret")
		w.Header().Set("Content-Type", "application/json")
		if secret == "bad-secret" {
			_, _ = io.WriteString(w, `{"success":false,"error-codes":["invalid-input-secret"]}`)
			return
		}
		_, _ = io.WriteString(w, `{"success":false,"error-codes":["invalid-input-response"]}`)
	}))
	defer siteverify.Close()
	e.s.forms.SetTurnstileURL(siteverify.URL)

	// Manual keys save: secret is write-only and never returned.
	rec := e.do(authed("PUT", "/api/sites/"+site+"/forms", withVersion(`{"enabled":true,"settings":{"turnstile_site_key":"0xMANUAL","turnstile_secret":"good-secret"}}`, "version", e.formsVersion(t, cookie, site))))
	if rec.Code != 200 {
		t.Fatalf("manual save: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "good-secret") || !strings.Contains(rec.Body.String(), `"turnstile_site_key":"0xMANUAL"`) || !strings.Contains(rec.Body.String(), `"turnstile_secret_set":true`) {
		t.Fatalf("manual view: %s", rec.Body.String())
	}
	// The test endpoint checks the stored secret with Cloudflare's siteverify.
	rec = e.do(authed("POST", "/api/sites/"+site+"/forms/turnstile/test", `{}`))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("test stored good secret: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(authed("POST", "/api/sites/"+site+"/forms/turnstile/test", `{"secret":"bad-secret"}`))
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != "forms.turnstile_secret_invalid" {
		t.Fatalf("test bad secret: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "bad-secret") || strings.Contains(e.logs.String(), "good-secret") || strings.Contains(e.logs.String(), "bad-secret") {
		t.Fatal("secret leaked in response or log")
	}
	var auditLeak int
	_ = e.s.db.R.QueryRow(`SELECT count(*) FROM audit_log WHERE details LIKE '%good-secret%' OR details LIKE '%bad-secret%'`).Scan(&auditLeak)
	if auditLeak != 0 {
		t.Fatal("secret leaked into audit")
	}

	// Wrong stored secret: a submission is held (not silently refused) and the panel warns.
	rec = e.do(authed("PUT", "/api/sites/"+site+"/forms", withVersion(`{"settings":{"turnstile_site_key":"0xMANUAL","turnstile_secret":"bad-secret"}}`, "version", e.formsVersion(t, cookie, site))))
	if rec.Code != 200 {
		t.Fatalf("save wrong secret: %d %s", rec.Code, rec.Body.String())
	}
	req := httptest.NewRequest(http.MethodPost, "https://manual.example.com/_zerostack/form", strings.NewReader("message=hello&cf-turnstile-response=dummy"))
	req.Host = "manual.example.com"
	req.RemoteAddr = "203.0.113.50:1"
	req.Header.Set("Origin", "https://manual.example.com")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	formRec := httptest.NewRecorder()
	e.s.forms.Handler().ServeHTTP(formRec, req)
	if formRec.Code != 200 || !strings.Contains(formRec.Body.String(), `"status":"sent"`) {
		t.Fatalf("submission with wrong secret: %d %s", formRec.Code, formRec.Body.String())
	}
	rec = e.do(authed("GET", "/api/sites/"+site+"/forms", ""))
	if !strings.Contains(rec.Body.String(), `"turnstile_problem":"invalid_secret"`) {
		t.Fatalf("panel warning missing: %s", rec.Body.String())
	}
	rec = e.do(authed("GET", "/api/sites/"+site+"/forms/turnstile", ""))
	if !strings.Contains(rec.Body.String(), `"problem":"invalid_secret"`) {
		t.Fatalf("turnstile status warning missing: %s", rec.Body.String())
	}
	var state, reason string
	_ = e.s.forms.Store().R.QueryRow(`SELECT state, reason FROM form_messages ORDER BY id DESC LIMIT 1`).Scan(&state, &reason)
	if state != "quarantine" || reason == "" {
		t.Fatalf("wrong secret submission: state=%s reason=%s", state, reason)
	}
	// Saving the right secret clears the warning.
	rec = e.do(authed("PUT", "/api/sites/"+site+"/forms", withVersion(`{"settings":{"turnstile_site_key":"0xMANUAL","turnstile_secret":"good-secret"}}`, "version", e.formsVersion(t, cookie, site))))
	if rec.Code != 200 {
		t.Fatalf("save good secret: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(authed("GET", "/api/sites/"+site+"/forms", ""))
	if !strings.Contains(rec.Body.String(), `"turnstile_problem":""`) {
		t.Fatalf("warning not cleared: %s", rec.Body.String())
	}
}

func TestFormsTurnstilePermissionDenied(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	fake.deny = true
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	authed := func(method, path, body string) req {
		return req{method: method, path: path, cookie: cookie, csrf: csrf, origin: origin, body: body}
	}
	site := createZipSite(t, e, cookie, csrf, "Denied", "denied.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	rec := e.do(authed("POST", "/api/sites/"+site+"/forms/turnstile/preview", `{}`))
	if rec.Code != http.StatusUnprocessableEntity || errCode(t, rec) != cloudflare.CodeMissingPermission || !strings.Contains(rec.Body.String(), `"permission":"turnstile_edit"`) {
		t.Fatalf("permission denied: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCloudflareTurnstilePermissionCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	rec := cfPost(e, cookie, csrf, "/api/cloudflare/accounts/cf_test/check", "{}")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"account_id":"acc-1"`) {
		t.Fatalf("check start: %d %s", rec.Code, rec.Body.String())
	}
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts/cf_test/check/turnstile_edit", `{"zone_id":"z1","zone":"example.com","account_id":"acc-1"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"name":"turnstile_edit"`) || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("turnstile permission ok: %d %s", rec.Code, rec.Body.String())
	}
	fake.mu.Lock()
	fake.deny = true
	fake.mu.Unlock()
	rec = cfPost(e, cookie, csrf, "/api/cloudflare/accounts/cf_test/check/turnstile_edit", `{"zone_id":"z1","zone":"example.com","account_id":"acc-1"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"missing"`) {
		t.Fatalf("turnstile permission missing: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFormsTurnstilePersistsIntentBeforeCreateAndRecoversLostAnswer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Lost", "lost.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()

	type seenCreate struct {
		name    string
		intents map[string]formsTurnstileIntent
		err     error
	}
	seen := make(chan seenCreate, 1)
	fake.onCreate = func(name string) {
		intents, err := e.s.loadTurnstileIntents(ctx)
		seen <- seenCreate{name: name, intents: intents, err: err}
	}
	fake.dropCreateResponse = true

	var plan struct {
		Confirm       string `json:"confirm"`
		Action        string `json:"action"`
		WidgetName    string `json:"widget_name"`
		WidgetSitekey string `json:"widget_sitekey"`
		OrphanWarning bool   `json:"orphan_warning"`
	}
	preview := func() {
		t.Helper()
		rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
		if rec.Code != 200 {
			t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
			t.Fatal(err)
		}
	}
	preview()
	if plan.Action != "create_widget" || plan.WidgetName != "ZeroStack 1" {
		t.Fatalf("first plan: %+v", plan)
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code == 200 {
		t.Fatalf("apply should report the lost answer: %s", rec.Body.String())
	}
	got := <-seen
	if got.err != nil {
		t.Fatal(got.err)
	}
	intent, ok := got.intents[site]
	if !ok || intent.WidgetName != "ZeroStack 1" || len(intent.Marker) != 8 || strings.Trim(intent.Marker, "0123456789abcdef") != "" {
		t.Fatalf("intent before create: %+v", intent)
	}
	if got.name != turnstileIntentName(intent.WidgetName, intent.Marker) {
		t.Fatalf("created name %q, intent %+v", got.name, intent)
	}
	if fake.creates != 1 || len(fake.widgets) != 1 {
		t.Fatalf("created %d widgets, have %d", fake.creates, len(fake.widgets))
	}
	var key string
	for k := range fake.widgets {
		key = k
	}
	intents, err := e.s.loadTurnstileIntents(ctx)
	if err != nil || intents[site].Marker == "" {
		t.Fatalf("intent lost after failed answer: %+v %v", intents, err)
	}

	// The retry adopts the one widget with our exact intent name and gets its secret with GET.
	fake.dropCreateResponse = false
	preview()
	if plan.Action != "unchanged" || plan.WidgetName != "ZeroStack 1" || plan.WidgetSitekey != key || plan.OrphanWarning {
		t.Fatalf("retry plan: %+v", plan)
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`)
	if rec.Code != 200 {
		t.Fatalf("retry apply: %d %s", rec.Code, rec.Body.String())
	}
	if fake.creates != 1 || len(fake.widgets) != 1 {
		t.Fatalf("a second widget was created: creates=%d widgets=%d", fake.creates, len(fake.widgets))
	}
	wv, _ := fake.widget(key)
	stored, err := e.s.secrets.Get(ctx, forms.TurnstileSecretName(site))
	if err != nil || stored != wv.Secret || stored == "" {
		t.Fatalf("stored secret %q, widget secret %q, err %v", stored, wv.Secret, err)
	}
	own, err := e.s.ownTurnstileWidgets(ctx)
	if err != nil || own[key] != wv.Name {
		t.Fatalf("ownership after retry: %v %v", own, err)
	}
	intents, err = e.s.loadTurnstileIntents(ctx)
	if err != nil || len(intents) != 0 {
		t.Fatalf("intent left after success: %v %v", intents, err)
	}
}

func TestFormsTurnstileRecoversAfterOwnershipSaveFailure(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "SaveFail", "savefail.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	if _, err := e.s.db.W.Exec(`CREATE TRIGGER block_turnstile_own BEFORE INSERT ON settings
		WHEN NEW.key = 'forms.turnstile_widgets' BEGIN SELECT RAISE(ABORT, 'save blocked'); END`); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Confirm       string `json:"confirm"`
		Action        string `json:"action"`
		WidgetSitekey string `json:"widget_sitekey"`
		OrphanWarning bool   `json:"orphan_warning"`
	}
	preview := func() {
		t.Helper()
		rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
		if rec.Code != 200 {
			t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
			t.Fatal(err)
		}
	}
	preview()
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code == 200 {
		t.Fatalf("apply should fail when ownership cannot be saved: %s", rec.Body.String())
	}
	if fake.creates != 1 || len(fake.widgets) != 1 {
		t.Fatalf("after failed save: creates=%d widgets=%d", fake.creates, len(fake.widgets))
	}
	var key string
	for k := range fake.widgets {
		key = k
	}
	own, err := e.s.ownTurnstileWidgets(ctx)
	if err != nil || len(own) != 0 {
		t.Fatalf("ownership saved despite failure: %v %v", own, err)
	}
	if _, err := e.s.db.W.Exec(`DROP TRIGGER block_turnstile_own`); err != nil {
		t.Fatal(err)
	}
	preview()
	if plan.Action != "unchanged" || plan.WidgetSitekey != key || plan.OrphanWarning {
		t.Fatalf("retry plan: %+v", plan)
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code != 200 {
		t.Fatalf("retry apply: %d %s", rec.Code, rec.Body.String())
	}
	if fake.creates != 1 || len(fake.widgets) != 1 {
		t.Fatalf("a second widget was created: creates=%d widgets=%d", fake.creates, len(fake.widgets))
	}
	own, err = e.s.ownTurnstileWidgets(ctx)
	if err != nil || own[key] == "" {
		t.Fatalf("ownership after retry: %v %v", own, err)
	}
	intents, err := e.s.loadTurnstileIntents(ctx)
	if err != nil || len(intents) != 0 {
		t.Fatalf("intent left after success: %v %v", intents, err)
	}
}

func TestFormsTurnstileDoesNotAdoptWidgetsThatDoNotMatchIntent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Foreign", "foreign.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	const marker = "00112233445566778899aabbccddeeff"
	if _, err := e.s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		formsTurnstileIntentsKey, fmt.Sprintf(`{"%s":{"account_id":"cf_test","cloudflare_account_id":"acc-1","widget_name":"ZeroStack 1","marker":"%s","created_at":%d}}`, site, marker, time.Now().UnixMilli())); err != nil {
		t.Fatal(err)
	}
	// Another installation's widget has the same name and domains but a different marker; ours is missing.
	fake.addWidget(fakeTurnstileWidget{Sitekey: "0xOTHER", Secret: "other-secret", Name: "ZeroStack 1 [zs:ffffffffffffffffffffffffffffffff]", Mode: "managed", Domains: []string{"foreign.example.com"}})
	var plan struct {
		Confirm       string `json:"confirm"`
		Action        string `json:"action"`
		WidgetName    string `json:"widget_name"`
		WidgetSitekey string `json:"widget_sitekey"`
		OrphanWarning bool   `json:"orphan_warning"`
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Action != "create_widget" || plan.WidgetName != "ZeroStack 2" || plan.WidgetSitekey != "" || !plan.OrphanWarning {
		t.Fatalf("plan: %+v", plan)
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code != 200 {
		t.Fatalf("apply: %d %s", rec.Code, rec.Body.String())
	}
	w, ok := fake.widget("0xOTHER")
	if !ok || w.Name != "ZeroStack 1 [zs:ffffffffffffffffffffffffffffffff]" || w.Secret != "other-secret" || fake.updateCount() != 0 || w.Domains[0] != "foreign.example.com" {
		t.Fatalf("foreign widget changed: %+v", w)
	}
	if fake.creates != 1 {
		t.Fatalf("created %d widgets", fake.creates)
	}
}

func TestFormsTurnstileRotatesSecretWhenGetOmitsIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Rotate", "rotate.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	fake.dropCreateResponse = true
	var plan struct {
		Confirm       string `json:"confirm"`
		Action        string `json:"action"`
		WidgetSitekey string `json:"widget_sitekey"`
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &plan) != nil {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	_ = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`)
	fake.dropCreateResponse = false
	fake.omitGetSecret = true
	rec = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &plan) != nil {
		t.Fatalf("retry preview: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code != 200 {
		t.Fatalf("retry apply: %d %s", rec.Code, rec.Body.String())
	}
	if fake.rotates != 1 {
		t.Fatalf("rotates = %d, want 1", fake.rotates)
	}
	w, _ := fake.widget(plan.WidgetSitekey)
	stored, err := e.s.secrets.Get(ctx, forms.TurnstileSecretName(site))
	if err != nil || stored != w.Secret || !strings.Contains(stored, "-rot-") {
		t.Fatalf("stored secret %q, widget secret %q, err %v", stored, w.Secret, err)
	}
}

func TestTurnstileCreateRejectedClassification(t *testing.T) {
	t.Parallel()
	definite := []*cloudflare.Error{
		{Code: cloudflare.CodeMissingPermission, Params: map[string]any{"permission": "turnstile_edit"}},
		{Code: cloudflare.CodeTokenInvalid},
		{Code: cloudflare.CodeRateLimited},
		{Code: cloudflare.CodePlanUnsupported},
		{Code: cloudflare.CodeZoneMissing},
		{Code: cloudflare.CodeAPI, Params: map[string]any{"status": 400}},
		{Code: cloudflare.CodeAPI, Params: map[string]any{"status": 422}},
	}
	for _, err := range definite {
		if !turnstileCreateRejected(err) {
			t.Errorf("not treated as definite rejection: %+v", err)
		}
	}
	ambiguous := []error{
		&cloudflare.Error{Code: cloudflare.CodeTimeout},
		&cloudflare.Error{Code: cloudflare.CodeAPI, Params: map[string]any{"status": 500}},
		&cloudflare.Error{Code: cloudflare.CodeAPI, Detail: "API reported success=false"},
		errors.New("connection reset"),
	}
	for _, err := range ambiguous {
		if turnstileCreateRejected(err) {
			t.Errorf("treated as definite rejection: %+v", err)
		}
	}
}

func TestFormsTurnstileDefiniteRejectionClearsIntent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Refused", "refused.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	fake.failCreateStatus = 403
	var plan struct {
		Confirm string `json:"confirm"`
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &plan) != nil {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`); rec.Code == 200 {
		t.Fatalf("apply should be refused: %s", rec.Body.String())
	}
	if fake.creates != 0 || len(fake.widgets) != 0 {
		t.Fatalf("refused create stored a widget: creates=%d widgets=%d", fake.creates, len(fake.widgets))
	}
	intents, err := e.s.loadTurnstileIntents(ctx)
	if err != nil || len(intents) != 0 {
		t.Fatalf("intent kept after a definite refusal: %v %v", intents, err)
	}
	status := e.getJSON(cookie, "/api/sites/"+site+"/forms/turnstile")
	if status.Code != 200 || strings.Contains(status.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("status after refusal: %d %s", status.Code, status.Body.String())
	}
	fake.failCreateStatus = 0
	rec = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("preview after refusal: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFormsTurnstileAmbiguousTimeoutKeepsIntentThenExpires(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Timeout", "timeout.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	fake.failCreateStatus = 500
	var plan struct {
		Confirm       string `json:"confirm"`
		Action        string `json:"action"`
		WidgetSitekey string `json:"widget_sitekey"`
		OrphanWarning bool   `json:"orphan_warning"`
	}
	rec := e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &plan) != nil {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body.String())
	}
	_ = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/apply", `{"confirm":"`+plan.Confirm+`"}`)
	if fake.creates != 0 || len(fake.widgets) != 0 {
		t.Fatalf("ambiguous create stored a widget: creates=%d widgets=%d", fake.creates, len(fake.widgets))
	}
	intents, err := e.s.loadTurnstileIntents(ctx)
	if err != nil || intents[site].Marker == "" {
		t.Fatalf("ambiguous answer lost its intent: %v %v", intents, err)
	}
	// Within the grace the missing widget is still a warning, not proof that nothing was created.
	fake.failCreateStatus = 0
	rec = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &plan) != nil || !plan.OrphanWarning {
		t.Fatalf("preview within grace: %d %s", rec.Code, rec.Body.String())
	}
	// After the grace a readable account with no marked widget clears the intent and warning.
	intent := intents[site]
	intent.CreatedAt = time.Now().Add(-11 * time.Minute).UnixMilli()
	intents[site] = intent
	if err := e.s.saveSettingMap(ctx, formsTurnstileIntentsKey, intents); err != nil {
		t.Fatal(err)
	}
	rec = e.postJSON(cookie, csrf, "/api/sites/"+site+"/forms/turnstile/preview", `{}`)
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("preview after grace: %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &plan); err != nil || plan.Action != "create_widget" {
		t.Fatalf("plan after grace: %s", rec.Body.String())
	}
	intents, err = e.s.loadTurnstileIntents(ctx)
	if err != nil || len(intents) != 0 {
		t.Fatalf("expired intent kept: %v %v", intents, err)
	}
	status := e.getJSON(cookie, "/api/sites/"+site+"/forms/turnstile")
	if status.Code != 200 || strings.Contains(status.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("status after expiry: %d %s", status.Code, status.Body.String())
	}
}

func TestFormsTurnstileManualKeysClearIntent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "ManualClear", "manualclear.example.com", map[string]string{"index.html": "<h1>x</h1>"})
	ctx := context.Background()
	if _, err := e.s.db.W.ExecContext(ctx, `INSERT INTO settings (key, value, updated_at) VALUES (?, ?, 1) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		formsTurnstileIntentsKey, fmt.Sprintf(`{"%s":{"account_id":"cf_test","cloudflare_account_id":"acc-1","widget_name":"ZeroStack 1","marker":"00112233","created_at":%d}}`, site, time.Now().UnixMilli())); err != nil {
		t.Fatal(err)
	}
	rec := e.getJSON(cookie, "/api/sites/"+site+"/forms/turnstile")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("status with pending intent: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.putJSON(cookie, csrf, "/api/sites/"+site+"/forms", withVersion(`{"settings":{"turnstile_site_key":"0xMANUAL","turnstile_secret":"manual-secret"}}`, "version", e.formsVersion(t, cookie, site)))
	if rec.Code != 200 {
		t.Fatalf("manual keys: %d %s", rec.Code, rec.Body.String())
	}
	intents, err := e.s.loadTurnstileIntents(ctx)
	if err != nil || len(intents) != 0 {
		t.Fatalf("manual keys kept the intent: %v %v", intents, err)
	}
	rec = e.getJSON(cookie, "/api/sites/"+site+"/forms/turnstile")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), `"orphan_warning":true`) {
		t.Fatalf("status after manual keys: %d %s", rec.Code, rec.Body.String())
	}
}

func TestFormsTurnstileForADomainThatIsNotAtCloudflare(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fake, srv := newFakeTurnstileCF(t)
	setupCFAccount(t, e, srv.URL)
	cookie, csrf := e.login()
	site := createZipSite(t, e, cookie, csrf, "Elsewhere", "www.example.net", map[string]string{"index.html": "<h1>x</h1>"})
	setUpTurnstile(t, e, cookie, csrf, site, "ZeroStack 1")
	if w, _ := fake.widget("0xNEW1"); len(w.Domains) != 1 || w.Domains[0] != "www.example.net" {
		t.Fatalf("widget: %+v", w)
	}

	// The zone could be in an account that cannot be read: nothing is guessed then.
	zones := []cfZoneRef{{AccountID: "cf_a"}}
	if _, ok := turnstileZone(publish.Site{}, zones, nil, []cfAccountProblem{{AccountID: "cf_b"}}); ok {
		t.Error("guessed although an account has a problem")
	}
	if _, ok := turnstileZone(publish.Site{}, zones, []string{"zone_read"}, nil); ok {
		t.Error("guessed although a permission is missing")
	}
	if _, ok := turnstileZone(publish.Site{}, nil, nil, nil); ok {
		t.Error("an account without zones")
	}
}
