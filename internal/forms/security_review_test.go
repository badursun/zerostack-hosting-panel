package forms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestTokenRenewalKeepsSinceAndIsNotTooFast(t *testing.T) {
	f := newFx(t)
	orig := f.token(testSite)
	f.advance(3 * time.Second)
	// First use succeeds; second use gets a renewed token with the same "since".
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "one", "_zs_token", orig), nil)
	if rec.Code != 200 {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "two", "_zs_token", orig), nil)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("used: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Token == "" {
		t.Fatalf("no renewed token: %s", rec.Body.String())
	}
	// Renewed token has the same since and is accepted at once (not "too_fast").
	origParts := strings.Split(orig, ".")
	renewedParts := strings.Split(body.Token, ".")
	if len(renewedParts) != 5 || renewedParts[2] != origParts[2] || renewedParts[3] == origParts[3] {
		t.Fatalf("renewed token parts: %v (orig %v)", renewedParts, origParts)
	}
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "renewed", "_zs_token", body.Token), func(r *http.Request) {
		r.RemoteAddr = "203.0.113.30:1"
	})
	if rec.Code != 200 {
		t.Fatalf("renewed token immediately: %d %s", rec.Code, rec.Body.String())
	}
	// Forged tokens get no renewed token.
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "forged", "_zs_token", "v1.1.1.aaaa.bbbb"), func(r *http.Request) {
		r.RemoteAddr = "203.0.113.31:1"
	})
	if rec.Code != 400 || strings.Contains(rec.Body.String(), `"token"`) {
		t.Fatalf("forged token response: %d %s", rec.Code, rec.Body.String())
	}
	// An old token also gets a renewed token with the old since; accepted at once.
	old := f.token(testSite)
	f.advance(25 * time.Hour)
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "old", "_zs_token", old), func(r *http.Request) {
		r.RemoteAddr = "203.0.113.32:1"
	})
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("old token: %d %s", rec.Code, rec.Body.String())
	}
	var renewed struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &renewed)
	if renewed.Token == "" || strings.Split(renewed.Token, ".")[2] != strings.Split(old, ".")[2] {
		t.Fatalf("old token renewal: %s", rec.Body.String())
	}
	rec = f.do(http.MethodPost, "/_zerostack/form", formBody("message", "old renewed", "_zs_token", renewed.Token), func(r *http.Request) {
		r.RemoteAddr = "203.0.113.33:1"
	})
	if rec.Code != 200 {
		t.Fatalf("old renewed immediately: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPreRestartTokenRenewal(t *testing.T) {
	f := newFx(t)
	old := f.token(testSite)
	f.advance(3 * time.Second)
	restarted, err := NewService(Options{
		Store: f.store, Main: f.main, MasterKey: f.master, Log: testLogger(t), Loc: time.UTC,
		ContentDir: f.dir + "/content", Secrets: f.box,
		Now: func() time.Time { return f.now },
	})
	if err != nil {
		t.Fatal(err)
	}
	do := func(tok string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "https://"+testHost+"/_zerostack/form", strings.NewReader(formBody("message", "x", "_zs_token", tok)))
		req.Host = testHost
		req.RemoteAddr = "203.0.113.44:1"
		req.Header.Set("Origin", "https://"+testHost)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		rec := httptest.NewRecorder()
		restarted.Handler().ServeHTTP(rec, req)
		return rec
	}
	rec := do(old)
	if rec.Code != 400 || errCodeOf(rec) != "form.token" {
		t.Fatalf("pre-restart: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Token == "" {
		t.Fatalf("pre-restart token got no renewal: %s", rec.Body.String())
	}
	if rec = do(body.Token); rec.Code != 200 {
		t.Fatalf("renewed after restart: %d %s", rec.Code, rec.Body.String())
	}
}

func TestTokenHelperRateLimitAndSiteCache(t *testing.T) {
	f := newFx(t)
	for i := 0; i < maxStaticBurst; i++ {
		rec := f.do(http.MethodGet, pathToken, "", nil)
		if rec.Code != 200 {
			t.Fatalf("token %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec := f.do(http.MethodGet, pathToken, "", nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("31st token: %d %s", rec.Code, rec.Body.String())
	}
	f2 := newFx(t)
	for i := 0; i < maxStaticBurst; i++ {
		rec := f2.do(http.MethodGet, pathHelper, "", nil)
		if rec.Code != 200 {
			t.Fatalf("helper %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	rec = f2.do(http.MethodGet, pathHelper, "", nil)
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("31st helper: %d %s", rec.Code, rec.Body.String())
	}

	// Site settings are cached for 2 seconds: a direct DB change shows up only after that.
	f3 := newFx(t)
	decodeTurnstile := func(rec *httptest.ResponseRecorder) string {
		var v struct {
			Turnstile string `json:"turnstile"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return v.Turnstile
	}
	if got := decodeTurnstile(f3.do(http.MethodGet, pathToken, "", nil)); got != "" {
		t.Fatalf("initial key = %q", got)
	}
	if _, err := f3.main.W.Exec(`UPDATE sites SET forms_settings = '{"turnstile_site_key":"0xKEY"}' WHERE id = ?`, testSite); err != nil {
		t.Fatal(err)
	}
	if got := decodeTurnstile(f3.do(http.MethodGet, pathToken, "", nil)); got != "" {
		t.Fatalf("settings were not cached: %q", got)
	}
	f3.advance(2 * time.Second)
	if got := decodeTurnstile(f3.do(http.MethodGet, pathToken, "", nil)); got != "0xKEY" {
		t.Fatalf("cache did not expire: %q", got)
	}
}

func TestLinkCountHashAndDailySalt(t *testing.T) {
	if n := countLinks("https://www.example.com"); n != 1 {
		t.Fatalf("https://www.example.com counts %d", n)
	}
	if n := countLinks("https://www.example.com/a www.example.org"); n != 2 {
		t.Fatalf("two links count %d", n)
	}
	f := newFx(t)
	sum := sha256.Sum256([]byte("same text"))
	if f.svc.hashText("same text") == hex.EncodeToString(sum[:]) {
		t.Fatal("text hash is plain SHA-256")
	}
	if first, again := f.svc.hashText("same text"), f.svc.hashText("same text"); first != again {
		t.Fatal("text hash is not deterministic")
	}
	ctx := context.Background()
	ip := netip.MustParseAddr("203.0.113.5")
	now := f.now
	h1, err := f.svc.ipHash(ctx, ip, now)
	if err != nil {
		t.Fatal(err)
	}
	h1b, _ := f.svc.ipHash(ctx, ip, now)
	if h1 != h1b || len(h1) != 64 {
		t.Fatalf("same-day hash: %s %s", h1, h1b)
	}
	var day string
	var salt []byte
	if err := f.store.R.QueryRow(`SELECT day, salt FROM form_ip_salts`).Scan(&day, &salt); err != nil || len(salt) != 32 {
		t.Fatalf("salt row: %v len=%d", err, len(salt))
	}
	next := now.Add(24 * time.Hour)
	h2, err := f.svc.ipHash(ctx, ip, next)
	if err != nil {
		t.Fatal(err)
	}
	if h2 == h1 {
		t.Fatal("address hash did not change with the day")
	}
	var rows int
	var newSalt []byte
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_ip_salts`).Scan(&rows)
	_ = f.store.R.QueryRow(`SELECT salt FROM form_ip_salts`).Scan(&newSalt)
	if rows != 1 || string(newSalt) == string(salt) {
		t.Fatalf("salts kept or reused: rows=%d", rows)
	}
	// Two links with www are not quarantined.
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "https://www.a.example https://www.b.example", "_zs_token", tok), nil)
	if rec.Code != 200 {
		t.Fatalf("two links: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if last := msgs[len(msgs)-1]; last.State != StateWaiting {
		t.Fatalf("two links quarantined: %+v", last)
	}
}

func TestPagePathFieldNamesAndBidiCleanup(t *testing.T) {
	if got := cleanPage("/contact?email=secret#frag", testHost); got != "/contact" {
		t.Fatalf("page query kept: %q", got)
	}
	if got := cleanPage("https://site.example.com/a/b?x=1", testHost); got != "/a/b" {
		t.Fatalf("absolute page: %q", got)
	}
	if got := cleanPage("https://evil.example/x", testHost); got != "/" {
		t.Fatalf("other host page: %q", got)
	}
	f := newFx(t)
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	body := formBody("na\nme", "a\u202Eb", "message", "ok\u2066", "_zs_token", tok, "_zs_page", "/contact?email=secret#frag")
	rec := f.do(http.MethodPost, "/_zerostack/form", body, nil)
	if rec.Code != 200 {
		t.Fatalf("submit: %d %s", rec.Code, rec.Body.String())
	}
	msgs := f.messages()
	if len(msgs) != 1 || msgs[0].Page != "/contact" {
		t.Fatalf("page stored: %+v", msgs)
	}
	fields, err := f.svc.Fields(msgs[0])
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, fl := range fields {
		seen[fl.Name] = fl.Value
	}
	if _, ok := seen["na\nme"]; ok {
		t.Fatalf("field name kept newline: %+v", fields)
	}
	if seen["na me"] != "ab" || seen["message"] != "ok" {
		t.Fatalf("cleaned fields: %+v", fields)
	}
}

func TestTurnstileDefaultDoesNotSendAddressAndCSP(t *testing.T) {
	f := newFx(t)
	var gotBody string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"success":true,"hostname":"site.example.com"}`)
	}))
	defer ts.Close()
	f.svc.turnstileURL = ts.URL
	ans, err := f.svc.defaultTurnstileVerify(context.Background(), "sec", "resp")
	if err != nil || !ans.Success || ans.Hostname != testHost {
		t.Fatalf("verify: %+v %v", ans, err)
	}
	if strings.Contains(gotBody, "remoteip") {
		t.Fatalf("visitor address sent to Turnstile: %q", gotBody)
	}
	if !strings.Contains(gotBody, "secret=sec") || !strings.Contains(gotBody, "response=resp") {
		t.Fatalf("verify body: %q", gotBody)
	}
	for _, rec := range []*httptest.ResponseRecorder{
		f.do(http.MethodGet, pathToken, "", nil),
		f.do(http.MethodGet, pathHelper, "", nil),
		f.do(http.MethodPost, pathForm, "a=b", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }),
		f.do(http.MethodGet, "/nope", "", nil),
	} {
		if csp := rec.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'unsafe-inline'" {
			t.Errorf("CSP = %q (status %d)", csp, rec.Code)
		}
		if rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Errorf("X-Frame-Options = %q", rec.Header().Get("X-Frame-Options"))
		}
	}
}

func TestUnavailableServiceAnswers503(t *testing.T) {
	f := newFx(t)
	svc, err := NewService(Options{
		Store: nil, Main: f.main, MasterKey: f.master, Log: testLogger(t), Loc: time.UTC,
		Unavailable: errors.New("forms database schema is newer"),
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "https://"+testHost+"/_zerostack/form/token", nil)
	req.Host = testHost
	req.Header.Set("Accept", "application/json")
	rec := httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || errCodeOf(rec) != "form.unavailable" {
		t.Fatalf("unavailable JSON: %d %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "https://"+testHost+"/_zerostack/form-helper.js", nil)
	req.Host = testHost
	rec = httptest.NewRecorder()
	svc.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable page: %d", rec.Code)
	}
}

func TestWaitingEvictsMultiMessageQuarantineWhenNoSentExists(t *testing.T) {
	f := newFx(t)
	old := f.now.AddDate(0, 0, -3).UnixMilli()
	for i := 0; i < MaxMessagesPerSite-2; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, fields_enc, size, ip_hash) VALUES (?, ?, 'waiting', x'00', 1, 'ip')`,
			testSite, old+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, err := f.store.W.Exec(`INSERT INTO form_messages (site_id, received_at, state, reason, fields_enc, size, ip_hash) VALUES (?, ?, 'quarantine', 'links', x'00', 1, 'spammer')`,
			testSite, old+int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	tok := f.token(testSite)
	f.advance(3 * time.Second)
	rec := f.do(http.MethodPost, "/_zerostack/form", formBody("message", "real", "_zs_token", tok), func(r *http.Request) { r.RemoteAddr = "198.51.100.60:1" })
	if rec.Code != 200 {
		t.Fatalf("post: %d %s", rec.Code, rec.Body.String())
	}
	var qCount, realCount int
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE state = 'quarantine'`).Scan(&qCount)
	_ = f.store.R.QueryRow(`SELECT count(*) FROM form_messages WHERE state != 'quarantine'`).Scan(&realCount)
	if qCount != 1 || realCount != MaxMessagesPerSite-1 {
		t.Fatalf("eviction: quarantine=%d real=%d", qCount, realCount)
	}
}

func TestBodySlotBounds(t *testing.T) {
	s := newAddrSlots(2, 1)
	r1, ok := s.acquire("a")
	if !ok {
		t.Fatal("a1")
	}
	if _, ok := s.acquire("a"); ok {
		t.Fatal("second body for same address allowed")
	}
	r2, ok := s.acquire("b")
	if !ok {
		t.Fatal("b1")
	}
	if _, ok := s.acquire("c"); ok {
		t.Fatal("global body slot limit not enforced")
	}
	r1()
	r2()
	r3, ok := s.acquire("c")
	if !ok {
		t.Fatal("body slots not released")
	}
	r3()
}
