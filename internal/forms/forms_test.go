package forms

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/db"
	"github.com/badursun/zerostack-hosting-panel/internal/manifest"
	"github.com/badursun/zerostack-hosting-panel/internal/netx"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const (
	testSite = "s_00000000000000000001"
	testHost = "site.example.com"
)

type fx struct {
	t      *testing.T
	dir    string
	main   *db.DB
	store  *Store
	svc    *Service
	box    *secrets.Box
	master []byte
	mu     sync.Mutex
	now    time.Time
	host   string
}

func newFx(t *testing.T) *fx {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	main, err := db.Open(ctx, filepath.Join(dir, "control", "zerostack.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { main.Close() })
	master := make([]byte, 32)
	rand.Read(master)
	box := secrets.NewBox(master, main.W, main.R)
	store, err := Open(ctx, filepath.Join(dir, "control", "forms.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if err := os.MkdirAll(filepath.Join(dir, "content"), 0o755); err != nil {
		t.Fatal(err)
	}
	f := &fx{t: t, dir: dir, main: main, store: store, box: box, master: master,
		now: time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC), host: testHost}
	now := int64(f.now.UnixMilli())
	if _, err := main.W.ExecContext(ctx, `INSERT INTO sites
		(id, name, state, opens_on, expires_on, current_generation, created_at, updated_at, owner_email, forms_enabled, forms_settings)
		VALUES (?, 'Test Site', 'active', '2026-01-01', '2030-01-01', 1, ?, ?, 'owner@example.com', 1, '{}')`,
		testSite, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := main.W.ExecContext(ctx, `INSERT INTO site_domains (domain, site_id, is_primary) VALUES (?, ?, 1)`, testHost, testSite); err != nil {
		t.Fatal(err)
	}
	f.writeManifest(map[string]string{testHost: testSite})
	proxies, _ := netx.ParseProxies("10.0.0.0/8")
	svc, err := NewService(Options{
		Store: store, Main: main, MasterKey: master, Log: testLogger(t), Loc: time.UTC,
		Proxies: proxies, ContentDir: filepath.Join(dir, "content"), Secrets: box,
		Now: func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	f.svc = svc
	return f
}

func testLogger(t *testing.T) *slog.Logger { return newTestLogger(t) }

func (f *fx) setNow(t time.Time) {
	f.mu.Lock()
	f.now = t
	f.mu.Unlock()
}

func (f *fx) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

func (f *fx) writeManifest(hosts map[string]string) {
	m := &manifest.Manifest{Version: manifest.Version, Serial: 1, GeneratedAt: f.now,
		PublicLang: "en", Sites: map[string]manifest.Site{}, Hosts: map[string]manifest.Host{}}
	for host, site := range hosts {
		m.Sites[site] = manifest.Site{State: manifest.StateActive, Index: 1}
		m.Hosts[host] = manifest.Host{Site: site}
	}
	if err := manifest.Write(filepath.Join(f.dir, "content", manifest.FileName), m); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) settings(raw string) {
	f.t.Helper()
	if _, err := f.main.W.Exec(`UPDATE sites SET forms_settings = ? WHERE id = ?`, raw, testSite); err != nil {
		f.t.Fatal(err)
	}
	f.svc.InvalidateSite(testSite)
}

func (f *fx) enable(host, site string, on bool) {
	f.t.Helper()
	v := 0
	if on {
		v = 1
	}
	if _, err := f.main.W.Exec(`UPDATE sites SET forms_enabled = ? WHERE id = ?`, v, site); err != nil {
		f.t.Fatal(err)
	}
	f.svc.InvalidateSite(site)
}

func (f *fx) do(method, path, body string, edit func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+f.host+path, strings.NewReader(body))
	req.Host = f.host
	req.RemoteAddr = "203.0.113.10:12345"
	req.Header.Set("Origin", "https://"+f.host)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
	}
	if edit != nil {
		edit(req)
	}
	rec := httptest.NewRecorder()
	f.svc.Handler().ServeHTTP(rec, req)
	return rec
}

func (f *fx) token(site string) string {
	req := httptest.NewRequest(http.MethodGet, "https://"+testHost+"/_zerostack/form/token", nil)
	req.Host = testHost
	rec := httptest.NewRecorder()
	f.svc.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		f.t.Fatalf("token: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		f.t.Fatalf("token body: %s (%v)", rec.Body.String(), err)
	}
	return out.Token
}

func (f *fx) messages() []Message {
	rows, err := f.store.R.Query(`SELECT id, site_id, received_at, state, reason, page, fields_enc, size, ip_hash, attempts, next_at, sent_at, last_error, text_hash FROM form_messages ORDER BY id`)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		var m Message
		if err := rows.Scan(&m.ID, &m.SiteID, &m.ReceivedAt, &m.State, &m.Reason, &m.Page, &m.FieldsEnc, &m.Size, &m.IPHash, &m.Attempts, &m.NextAt, &m.SentAt, &m.LastError, &m.TextHash); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func formBody(kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v.Encode()
}

func errCodeOf(rec *httptest.ResponseRecorder) string {
	var m struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return m.Error.Code
}

func TestHostRoutesHeadersAndHelper(t *testing.T) {
	f := newFx(t)
	// Unknown host and panel paths do not exist on the forms listener.
	rec := f.do(http.MethodGet, "/api/session", "", func(r *http.Request) { r.Host = "unknown.example.com" })
	if rec.Code != 404 {
		t.Fatalf("unknown host: %d", rec.Code)
	}
	rec = f.do(http.MethodGet, "/api/health", "", nil)
	if rec.Code != 404 || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("panel path on forms listener: %d", rec.Code)
	}
	// Forms off = 404 without explanation.
	f.enable(testHost, testSite, false)
	if rec := f.do(http.MethodGet, "/_zerostack/form/token", "", nil); rec.Code != 404 {
		t.Fatalf("forms off: %d", rec.Code)
	}
	f.enable(testHost, testSite, true)

	// Token endpoint: no-store, no cookies, JSON.
	rec = f.do(http.MethodGet, "/_zerostack/form/token", "", nil)
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("token: %d %v", rec.Code, rec.Header())
	}
	var tok struct {
		Token     string `json:"token"`
		Turnstile string `json:"turnstile"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &tok); err != nil || !strings.HasPrefix(tok.Token, "v1.") || tok.Turnstile != "" {
		t.Fatalf("token body: %s", rec.Body.String())
	}

	// Helper: cache and ETag, JS byte equality on 200 and 304.
	rec = f.do(http.MethodGet, "/_zerostack/form-helper.js", "", func(r *http.Request) { r.Host = testHost })
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "public, max-age=3600" || rec.Header().Get("ETag") == "" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("helper: %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(rec.Body.String(), "/_zerostack/form/token") {
		t.Fatalf("helper body: %q", rec.Body.String())
	}
	etag := rec.Header().Get("ETag")
	rec = f.do(http.MethodGet, "/_zerostack/form-helper.js", "", func(r *http.Request) {
		r.Host = testHost
		r.Header.Set("If-None-Match", etag)
	})
	if rec.Code != 304 || rec.Body.Len() != 0 {
		t.Fatalf("helper 304: %d %q", rec.Code, rec.Body.String())
	}
}

func TestSubmitStoresWaitingWithCleanedFieldsAndEncryption(t *testing.T) {
	f := newFx(t)
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	body := formBody("name", " Ayşe\x00 ", "message", "Merhaba\r\nDünya\x07", "_zs_token", tok, "_zs_page", "/contact")
	rec := f.do(http.MethodPost, "/_zerostack/form", body, nil)
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].State != StateWaiting || msgs[0].Reason != "" || msgs[0].Page != "/contact" {
		t.Fatalf("messages: %+v", msgs)
	}
	fields, err := f.svc.Fields(msgs[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(fields) != 2 || fields[0].Name != "message" || fields[0].Value != "Merhaba\nDünya" || fields[1].Name != "name" || fields[1].Value != " Ayşe " {
		t.Fatalf("fields: %+v", fields)
	}
	if strings.Contains(string(msgs[0].FieldsEnc), "Merhaba") || strings.Contains(string(msgs[0].FieldsEnc), "Ayşe") {
		t.Fatal("fields stored unencrypted")
	}
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) string {
	var m struct {
		Status string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("status body: %s", rec.Body.String())
	}
	return m.Status
}

func TestMissingTokenQuarantinedAndInvalidTokenRefused(t *testing.T) {
	f := newFx(t)
	// No token: no-JavaScript submission is stored in quarantine, response says sent.
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "no js"), nil)
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("no token: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].State != StateQuarantine || msgs[0].Reason != "no_token" {
		t.Fatalf("no token stored: %+v", msgs)
	}
	// Forged token is refused and nothing new is stored.
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "forged", "_zs_token", "v1.1.aaaa.bbbb"), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("forged token: %d %s", rec.Code, rec.Body.String())
	}
	// A valid token for another site is refused.
	otherTok := f.svc.IssueToken("s_other")
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "other", "_zs_token", otherTok), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("other site token: %d %s", rec.Code, rec.Body.String())
	}
	// Used token is refused.
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "one", "_zs_token", tok), nil)
	if rec.Code != 200 {
		t.Fatalf("first use: %d %s", rec.Code, rec.Body.String())
	}
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "two", "_zs_token", tok), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("used token: %d %s", rec.Code, rec.Body.String())
	}
	// Token older than 24h is refused.
	oldTok := f.token(testSite)
	f.advance(25 * time.Hour)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "old", "_zs_token", oldTok), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("old token: %d %s", rec.Code, rec.Body.String())
	}
	// After a restart, tokens from before are refused; the helper asks for a new one.
	liveTok := f.token(testSite)
	f.advance(3 * time.Second)
	proxies, _ := netx.ParseProxies("10.0.0.0/8")
	restarted, err := NewService(Options{
		Store: f.store, Main: f.main, MasterKey: f.master, Log: testLogger(t), Loc: time.UTC,
		Proxies: proxies, ContentDir: filepath.Join(f.dir, "content"), Secrets: f.box,
		Now: func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://"+testHost+"/_zerostack/form", strings.NewReader(formBody("message", "restart", "_zs_token", liveTok)))
	req.Host = testHost
	req.RemoteAddr = "203.0.113.10:1"
	req.Header.Set("Origin", "https://"+testHost)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	restarted.Handler().ServeHTTP(rec, req)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("pre-restart token: %d %s", rec.Code, rec.Body.String())
	}
}

func TestOriginTrapAndQuarantine(t *testing.T) {
	f := newFx(t)
	// Foreign Origin refused.
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "x"), func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") })
	if rec.Code != 403 || errCodeOf(rec) != "form.origin" {
		t.Fatalf("foreign origin: %d %s", rec.Code, rec.Body.String())
	}
	// Missing/null Origin goes on as no browser and is quarantined when otherwise valid.
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "none", "_zs_token", tok), func(r *http.Request) { r.Header.Del("Origin") })
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("missing origin: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].State != StateQuarantine || msgs[0].Reason != "no_browser" {
		t.Fatalf("no browser: %+v", msgs)
	}
	// Trap filled: answered sent, counted, nothing stored, even with a bad token.
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "bot", "_zs_trap", "http://spam", "_zs_token", "bad"), func(r *http.Request) { r.RemoteAddr = "203.0.113.20:1" })
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("trap: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(f.messages()); n != 1 {
		t.Fatalf("trap stored a message: %d", n)
	}
	var traps int
	_ = f.store.R.QueryRow(`SELECT count FROM form_trap_counts WHERE site_id = ?`, testSite).Scan(&traps)
	if traps != 1 {
		t.Fatalf("trap count = %d", traps)
	}
	// Sent within 2 s after the token -> quarantine too_fast.
	tok = f.token(testSite)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "fast", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.21:1" })
	if rec.Code != 200 {
		t.Fatalf("too fast: %d %s", rec.Code, rec.Body.String())
	}
	msgs = f.messages()
	if msgs[len(msgs)-1].State != StateQuarantine || msgs[len(msgs)-1].Reason != "too_fast" {
		t.Fatalf("too fast stored: %+v", msgs[len(msgs)-1])
	}
	// More than 3 links -> quarantine, and the response does not reveal it.
	tok = f.token(testSite)
	f.advance(3 * time.Second)
	links := "https://a.example https://b.example https://c.example https://d.example"
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", links, "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.22:1" })
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("links: %d %s", rec.Code, rec.Body.String())
	}
	msgs = f.messages()
	if msgs[len(msgs)-1].Reason != "links" || msgs[len(msgs)-1].State != StateQuarantine {
		t.Fatalf("links stored: %+v", msgs[len(msgs)-1])
	}
}

func TestDuplicateAndSiteDailyQuarantine(t *testing.T) {
	f := newFx(t)
	for i := 0; i < 3; i++ {
		tok := f.token(testSite)
		f.advance(3 * time.Second)
		rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "same text", "_zs_token", tok), func(r *http.Request) {
			r.RemoteAddr = "203.0.113." + string(rune('3'+i)) + ":1"
		})
		if rec.Code != 200 {
			t.Fatalf("post %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	msgs := f.messages()
	if len(msgs) != 3 || msgs[0].State != StateWaiting || msgs[1].State != StateWaiting || msgs[2].State != StateQuarantine || msgs[2].Reason != "duplicate" {
		t.Fatalf("duplicate states: %+v", msgs)
	}
	// 50 messages of a site in a day -> the next is quarantined with site_limit.
	for i := 0; i < 50; i++ {
		now := f.now.Add(time.Second).UnixMilli()
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash, text_hash) VALUES (?, ?, 'waiting', x'00', 1, ?, ?)`,
			testSite, now, "other", "h"); err != nil {
			t.Fatal(err)
		}
		f.advance(time.Second)
	}
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "new text", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.99:1" })
	if rec.Code != 200 {
		t.Fatalf("site limit post: %d %s", rec.Code, rec.Body.String())
	}
	msgs = f.messages()
	last := msgs[len(msgs)-1]
	if last.State != StateQuarantine || last.Reason != "site_limit" {
		t.Fatalf("site limit: %+v", last)
	}
}

func TestRequestAndMessageRateLimits(t *testing.T) {
	f := newFx(t)
	body := formBody("message", "bot", "_zs_trap", "filled")
	// Address burst: 20 allowed, 21st 429 with Retry-After.
	for i := 0; i < maxAddressBurst; i++ {
		rec := f.do(http.MethodPost, "/_zerostack/form", body, nil)
		if rec.Code != 200 {
			t.Fatalf("burst %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := f.do(http.MethodPost, "/_zerostack/form", body, nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || errCodeOf(rec) != "form.busy" {
		t.Fatalf("21st: %d %q %s", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
	}
	f.advance(10 * time.Second)
	if rec = f.do(http.MethodPost, "/_zerostack/form", body, nil); rec.Code != 200 {
		t.Fatalf("after refill: %d %s", rec.Code, rec.Body.String())
	}

	// Site burst: 60 allowed across addresses, 61st from a new address gets 429.
	f2 := newFx(t)
	for i := 0; i < maxSiteBurst; i++ {
		remote := "203.0.113." + itoa(i%200+1) + ":" + itoa(1000+i)
		rec := f2.do(http.MethodPost, "/_zerostack/form", body, func(r *http.Request) { r.RemoteAddr = remote })
		if rec.Code != 200 {
			t.Fatalf("site burst %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec = f2.do(http.MethodPost, "/_zerostack/form", body, func(r *http.Request) { r.RemoteAddr = "198.51.100.5:1" })
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("site 61st: %d %s", rec.Code, rec.Body.String())
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestMessageAddressBurstAndDailyLimit(t *testing.T) {
	f := newFx(t)
	post := func(remote string) *httptest.ResponseRecorder {
		tok := f.token(testSite)
		f.advance(3 * time.Second)
		return f.do(http.MethodPost, "/_zerostack/form", formBody("message", "hello "+itoa(len(f.messages())), "_zs_token", tok), func(r *http.Request) {
			r.RemoteAddr = remote
			r.Header.Set("Origin", "https://"+testHost)
		})
	}
	for i := 0; i < 3; i++ {
		if rec := post("203.0.113.50:1"); rec.Code != 200 {
			t.Fatalf("post %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if rec := post("203.0.113.50:1"); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("4th message: %d %s", rec.Code, rec.Body.String())
	}
	// After 5 minutes one more is allowed, then another 5 minutes, up to the daily 10.
	f.advance(5 * time.Minute)
	count := 3
	for count < 10 {
		rec := post("203.0.113.50:1")
		if rec.Code != 200 {
			t.Fatalf("message %d after 5min: %d %s", count+1, rec.Code, rec.Body.String())
		}
		count++
		if count < 10 {
			if rec := post("203.0.113.50:1"); rec.Code != 429 {
				t.Fatalf("expected 429 at %d: %d", count, rec.Code)
			}
			f.advance(5 * time.Minute)
		}
	}
	// Daily limit: even well after 5 minutes, the 11th message today is refused.
	f.advance(5 * time.Minute)
	if rec := post("203.0.113.50:1"); rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("11th today: %d %s", rec.Code, rec.Body.String())
	}
	// Next day works again.
	f.advance(24 * time.Hour)
	if rec := post("203.0.113.50:1"); rec.Code != 200 {
		t.Fatalf("next day: %d %s", rec.Code, rec.Body.String())
	}
}

func TestBodyAndFieldLimits(t *testing.T) {
	f := newFx(t)
	cases := []struct {
		name, body, ct string
		want           int
		code           string
	}{
		{"body too large", "a=" + strings.Repeat("x", maxBodyBytes), "application/x-www-form-urlencoded", 413, "form.too_large"},
		{"too many fields", manyFields(41), "application/x-www-form-urlencoded", 413, "form.too_large"},
		{"long value", "a=" + strings.Repeat("x", MaxFieldValueRunes+1), "application/x-www-form-urlencoded", 413, "form.too_large"},
		{"long name", strings.Repeat("n", MaxFieldNameRunes+1) + "=v", "application/x-www-form-urlencoded", 413, "form.too_large"},
		{"unknown type", "a=b", "text/plain", 400, "form.invalid"},
		{"file part", "--b\r\nContent-Disposition: form-data; name=\"f\"; filename=\"x.txt\"\r\n\r\nx\r\n--b--\r\n", "multipart/form-data; boundary=b", 400, "form.invalid"},
		{"invalid utf8", "a=%ff", "application/x-www-form-urlencoded", 400, "form.invalid"},
	}
	for _, c := range cases {
		rec := f.do(http.MethodPost, "/_zerostack/form", c.body, func(r *http.Request) {
			r.Header.Set("Content-Type", c.ct)
			r.RemoteAddr = "203.0.113." + itoa(len(c.name)+10) + ":1"
		})
		if rec.Code != c.want || errCodeOf(rec) != c.code {
			t.Errorf("%s: %d %s, want %d %s", c.name, rec.Code, rec.Body.String(), c.want, c.code)
		}
		f.advance(11 * time.Second)
	}
	// Multipart without files works.
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	mp := "--b\r\nContent-Disposition: form-data; name=\"message\"\r\n\r\nhello\r\n--b\r\nContent-Disposition: form-data; name=\"_zs_token\"\r\n\r\n" + tok + "\r\n--b--\r\n"
	rec := f.do(http.MethodPost, "/_zerostack/form", mp, func(r *http.Request) {
		r.Header.Set("Content-Type", "multipart/form-data; boundary=b")
		r.RemoteAddr = "198.51.100.80:1"
	})
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("multipart: %d %s", rec.Code, rec.Body.String())
	}
}

func manyFields(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString("f" + itoa(i) + "=v")
	}
	return b.String()
}

func TestNonJSONResponsesAndThanksPath(t *testing.T) {
	f := newFx(t)
	f.settings(`{"thanks_path":"/thanks"}`)
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "hi", "_zs_token", tok), func(r *http.Request) {
		r.Header.Del("Accept")
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/thanks" || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("thanks redirect: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Without thanks_path a small page is rendered in the site's language.
	f.settings(`{}`)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "hi"), func(r *http.Request) {
		r.Header.Del("Accept")
		r.RemoteAddr = "198.51.100.20:1"
	})
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") || !strings.Contains(rec.Body.String(), "Message sent") {
		t.Fatalf("small page: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTurnstile(t *testing.T) {
	f := newFx(t)
	f.settings(`{"turnstile_site_key":"0x4AAA"}`)
	if err := f.box.Set(context.Background(), TurnstileSecretName(testSite), "secret"); err != nil {
		t.Fatal(err)
	}
	// Missing response -> challenge.
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "x", "_zs_token", tok), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.challenge" {
		t.Fatalf("missing response: %d %s", rec.Code, rec.Body.String())
	}
	var answer TurnstileAnswer
	var verr error
	f.svc.turnstile = func(ctx context.Context, secret, response string) (TurnstileAnswer, error) {
		return answer, verr
	}
	post := func(remote string) *httptest.ResponseRecorder {
		tok := f.token(testSite)
		f.advance(3 * time.Second)
		return f.do(http.MethodPost, "/_zerostack/form", formBody("message", "x", "_zs_token", tok, "cf-turnstile-response", "resp"), func(r *http.Request) { r.RemoteAddr = remote })
	}
	answer, verr = TurnstileAnswer{Success: false}, nil
	if rec := post("203.0.113.60:1"); rec.Code != 400 || errCodeOf(rec) != "form.challenge" {
		t.Fatalf("wrong challenge: %d %s", rec.Code, rec.Body.String())
	}
	answer = TurnstileAnswer{Success: true, Hostname: "other.example.com"}
	if rec := post("203.0.113.61:1"); rec.Code != 400 || errCodeOf(rec) != "form.challenge" {
		t.Fatalf("hostname mismatch: %d %s", rec.Code, rec.Body.String())
	}
	answer, verr = TurnstileAnswer{}, io.ErrUnexpectedEOF
	if rec := post("203.0.113.62:1"); rec.Code != 200 {
		t.Fatalf("unavailable: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if last := msgs[len(msgs)-1]; last.State != StateQuarantine || last.Reason != "turnstile_unavailable" {
		t.Fatalf("unavailable stored: %+v", last)
	}
	answer, verr = TurnstileAnswer{Success: true, Hostname: testHost}, nil
	if rec := post("203.0.113.63:1"); rec.Code != 200 {
		t.Fatalf("ok: %d %s", rec.Code, rec.Body.String())
	}
	msgs = f.messages()
	if last := msgs[len(msgs)-1]; last.State != StateWaiting || last.Reason != "" {
		t.Fatalf("ok stored: %+v", last)
	}
}

func TestVisitorIP(t *testing.T) {
	f := newFx(t)
	req := func(remote, xff, cf string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.RemoteAddr = remote
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		if cf != "" {
			r.Header.Set("CF-Connecting-IP", cf)
		}
		return r
	}
	if got := f.svc.visitorIP(req("203.0.113.7:1", "198.51.100.1", "203.0.113.200")).String(); got != "203.0.113.7" {
		t.Fatalf("untrusted headers used: %s", got)
	}
	if got := f.svc.visitorIP(req("10.1.2.3:1", "198.51.100.1", "203.0.113.200")).String(); got != "198.51.100.1" {
		t.Fatalf("trusted proxy XFF: %s", got)
	}
	if got := f.svc.visitorIP(req("10.1.2.3:1", "173.245.48.10", "203.0.113.200")).String(); got != "203.0.113.200" { // scan-private:allow (Cloudflare published range)
		t.Fatalf("Cloudflare header: %s", got)
	}
	// Spoofed CF-Connecting-IP without Cloudflare before it is ignored.
	if got := f.svc.visitorIP(req("10.1.2.3:1", "198.51.100.1", "203.0.113.200")).String(); got != "198.51.100.1" {
		t.Fatalf("spoofed Cloudflare header: %s", got)
	}
	if got := f.svc.visitorIP(req("[2001:db8:abcd:1234::1]:1", "", "")).String(); got != "2001:db8:abcd:1234::" {
		t.Fatalf("IPv6 /64: %s", got)
	}
}

func TestConcurrencyLimits(t *testing.T) {
	c := newConcurrency(2, 1)
	rel1, ok := c.acquire("a")
	if !ok {
		t.Fatal("a1")
	}
	if _, ok := c.acquire("a"); ok {
		t.Fatal("second request for site a allowed over per-site limit")
	}
	rel2, ok := c.acquire("b")
	if !ok {
		t.Fatal("b1")
	}
	if _, ok := c.acquire("c"); ok {
		t.Fatal("global limit not enforced")
	}
	rel1()
	rel2()
	rel3, ok := c.acquire("c")
	if !ok {
		t.Fatal("slot not released")
	}
	rel3()
}

func TestSlowBodiesHoldOnlyBodySlots(t *testing.T) {
	f := newFx(t)
	// Four slow bodies from one address: the fourth is refused by the per-address body
	// limit (3), but work slots stay free and normal requests from other addresses pass.
	start := make(chan struct{}, bodySlotsAddr)
	block := make(chan struct{})
	var wg sync.WaitGroup
	codes := make(chan int, bodySlotsAddr)
	for i := 0; i < bodySlotsAddr; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "https://"+testHost+"/_zerostack/form", nil)
			req.Host = testHost
			req.RemoteAddr = "203.0.113.90:1"
			req.Header.Set("Origin", "https://"+testHost)
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "application/json")
			req.Body = &blockingBody{start: start, block: block}
			rec := httptest.NewRecorder()
			f.svc.Handler().ServeHTTP(rec, req)
			codes <- rec.Code
		}()
	}
	for i := 0; i < bodySlotsAddr; i++ {
		<-start
	}
	// Same address gets 503 at once for its 4th slow body.
	rec := f.do(http.MethodPost, "/_zerostack/form", "a=b", func(r *http.Request) { r.RemoteAddr = "203.0.113.90:1" })
	if rec.Code != 503 || errCodeOf(rec) != "form.busy" {
		t.Fatalf("4th slow body from same address: %d %s", rec.Code, rec.Body.String())
	}
	// Another address is not blocked: work slots were never taken by the slow bodies.
	rec = f.do(http.MethodPost, "/_zerostack/form", "a=b", func(r *http.Request) { r.RemoteAddr = "203.0.113.91:1" })
	if rec.Code == 503 {
		t.Fatalf("other address blocked by slow bodies: %d %s", rec.Code, rec.Body.String())
	}
	close(block)
	wg.Wait()
	close(codes)
}

type blockingBody struct {
	start chan struct{}
	block chan struct{}
	done  bool
}

func (b *blockingBody) Read(p []byte) (int, error) {
	if !b.done {
		b.done = true
		b.start <- struct{}{}
		<-b.block
		return 0, io.EOF
	}
	return 0, io.EOF
}
func (b *blockingBody) Close() error { return nil }

func TestStorageBoundsTrimOldestSentThenQuarantine(t *testing.T) {
	f := newFx(t)
	// Fill 200 messages with waiting (none sent) -> new waiting message is refused.
	old := f.now.AddDate(0, 0, -3).UnixMilli()
	for i := 0; i < MaxMessagesPerSite; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash) VALUES (?, ?, 'waiting', x'00', 1, 'ip')`,
			testSite, old+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "overflow", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.55:1" })
	if rec.Code != 503 || errCodeOf(rec) != "form.unavailable" {
		t.Fatalf("full storage: %d %s", rec.Code, rec.Body.String())
	}
	// A quarantine message cannot push the real one out: it is dropped, response stays sent.
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "suspicious"), func(r *http.Request) { r.RemoteAddr = "203.0.113.56:1" })
	if rec.Code != 200 || decodeStatus(t, rec) != "sent" {
		t.Fatalf("quarantine when full: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != MaxMessagesPerSite {
		t.Fatalf("quarantine pushed real messages out: %d", len(msgs))
	}
	// Mark one oldest message sent: it is removed to make room for a waiting message.
	if _, err := f.store.W.Exec(`UPDATE form_messages SET state = 'sent' WHERE id = (SELECT id FROM form_messages ORDER BY id LIMIT 1)`); err != nil {
		t.Fatal(err)
	}
	tok = f.token(testSite)
	f.advance(3 * time.Second)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "fits", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.57:1" })
	if rec.Code != 200 {
		t.Fatalf("after sent trim: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(f.messages()); n != MaxMessagesPerSite {
		t.Fatalf("count after trim = %d", n)
	}
}

func TestQuarantineHasItsOwnBoundAndDoesNotCountForSiteLimit(t *testing.T) {
	f := newFx(t)
	for i := 0; i < MaxQuarantinePerSite; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, reason, fields_enc, size, ip_hash) VALUES (?, ?, 'quarantine', 'links', x'00', 1, 'ip')`,
			testSite, f.now.UnixMilli()+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	// Another quarantine message trims the oldest quarantine, not a real message.
	if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash) VALUES (?, ?, 'waiting', x'00', 1, 'ip')`,
		testSite, f.now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "suspicious"), func(r *http.Request) { r.RemoteAddr = "203.0.113.70:1" })
	if rec.Code != 200 {
		t.Fatalf("quarantine insert: %d %s", rec.Code, rec.Body.String())
	}
	var qCount, realCount int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ? AND state = 'quarantine'`, testSite).Scan(&qCount)
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE site_id = ? AND state != 'quarantine'`, testSite).Scan(&realCount)
	if qCount != MaxQuarantinePerSite || realCount != 1 {
		t.Fatalf("quarantine=%d real=%d", qCount, realCount)
	}
	// 50 quarantine messages do not count for the 50 real messages a day limit.
	f2 := newFx(t)
	for i := 0; i < 60; i++ {
		if _, err := f2.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, reason, fields_enc, size, ip_hash) VALUES (?, ?, 'quarantine', 'links', x'00', 1, 'ip')`,
			testSite, f2.now.UnixMilli()+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	tok := f2.token(testSite)
	f2.advance(3 * time.Second)
	rec = f2.do(http.MethodPost, "/_zerostack/form", formBody("message", "real", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "203.0.113.71:1" })
	if rec.Code != 200 {
		t.Fatalf("real after quarantine: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f2.messages()
	if msgs[len(msgs)-1].State != StateWaiting || msgs[len(msgs)-1].Reason != "" {
		t.Fatalf("quarantine counted for site limit: %+v", msgs[len(msgs)-1])
	}
}

// TestNoHardCodedPanelOrSecretLeak ensures the forms listener never sets a cookie or serves
// the panel session cookie name.
func TestNoCookies(t *testing.T) {
	f := newFx(t)
	for _, c := range []struct{ method, path string }{{"GET", pathToken}, {"GET", pathHelper}, {"POST", pathForm}} {
		rec := f.do(c.method, c.path, "a=b", nil)
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("%s %s set cookie", c.method, c.path)
		}
		if strings.Contains(strings.ToLower(rec.Header().Get("Content-Type")), "session") {
			t.Errorf("unexpected session content type")
		}
	}
}
