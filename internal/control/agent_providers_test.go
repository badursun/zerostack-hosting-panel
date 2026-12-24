package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/badursun/zerostack-hosting-panel/internal/agent/provider"
	"github.com/badursun/zerostack-hosting-panel/internal/config"
	"github.com/badursun/zerostack-hosting-panel/internal/secrets"
)

const agentTestKey = "sk-ant-canary-key-0123456789"

// fakeAgentVendor answers like the Claude API (models, messages) and OpenCode Go (usage).
type fakeAgentVendor struct {
	mu    sync.Mutex
	keys  []string
	paths []string
}

func newFakeAgentVendor(t *testing.T, e *env) *fakeAgentVendor {
	f := &fakeAgentVendor{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("x-api-key")
		if key == "" {
			key = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		f.mu.Lock()
		f.keys = append(f.keys, key)
		f.paths = append(f.paths, r.URL.Path)
		f.mu.Unlock()
		if key != agentTestKey {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"claude-opus-5-6","display_name":"Claude Opus 5.6","max_input_tokens":1000000,"max_tokens":128000},
				{"id":"claude-sonnet-5-6","display_name":"Claude Sonnet 5.6","max_input_tokens":1000000,"max_tokens":128000}],"has_more":false}`)
		case "/v1/usage":
			_, _ = io.WriteString(w, `{"rolling":{"status":"ok","percent":10,"resetsAt":"2026-12-24T15:00:00Z"}}`)
		case "/v1/messages":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":1000000,\"output_tokens\":1}}}\n\n"+
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1000000}}\n\n"+
				"data: {\"type\":\"message_stop\"}\n\n")
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	e.s.agentProv.base = map[string]string{provider.KindAnthropic: srv.URL, provider.KindOpenCode: srv.URL}
	return f
}

func addAgentProvider(t *testing.T, e *env, cookie *http.Cookie, csrf, kind, key string) map[string]any {
	t.Helper()
	rec := e.do(req{method: "POST", path: "/api/agent/providers", origin: origin, cookie: cookie, csrf: csrf,
		body: `{"kind":"` + kind + `","name":" My ` + kind + ` ","key":"` + key + `"}`})
	if rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body.String())
	}
	return decodeBody(t, rec)
}

func TestAgentProvidersAddCheckChangeRemove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	vendor := newFakeAgentVendor(t, e)
	cookie, csrf := e.login()
	var bodies strings.Builder

	p := addAgentProvider(t, e, cookie, csrf, provider.KindAnthropic, agentTestKey)
	id := p["id"].(string)
	if p["name"] != "My anthropic" || p["state"] != "unchecked" || p["key_hint"] == "" || !strings.HasPrefix(id, "ap_") {
		t.Fatalf("added: %v", p)
	}
	if stored, err := e.s.secrets.Get(context.Background(), agentKeySecret(id)); err != nil || stored != agentTestKey {
		t.Fatalf("key secret: %q %v", stored, err)
	}

	rec := e.do(req{method: "POST", path: "/api/agent/providers/" + id + "/check", origin: origin, cookie: cookie, csrf: csrf})
	bodies.WriteString(rec.Body.String())
	if rec.Code != 200 || decodeBody(t, rec)["state"] != "ok" {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}

	// Models, with the table price, then the user's own price for one model.
	rec = e.do(req{method: "GET", path: "/api/agent/providers/" + id + "/models", cookie: cookie})
	bodies.WriteString(rec.Body.String())
	assertNoUnexpectedNulls(t, "agent provider", "/api/agent/providers/{id}/models", rec)
	var list struct {
		Models []agentModelView `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Models) != 2 {
		t.Fatalf("models: %d %s", rec.Code, rec.Body.String())
	}
	if pr := list.Models[0].Price; pr == nil || pr.Source != provider.PriceTable || pr.Date == "" || list.Models[0].Context != 1000000 {
		t.Fatalf("table price: %+v", list.Models[0])
	}
	rec = e.do(req{method: "PATCH", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf,
		body: `{"prices":{"claude-opus-5-6":{"input":1,"output":2,"cache_read":0,"cache_write":0,"date":"2026-12-24"}},"limits":{"tokens_per_day":500000,"usd_per_day":3.5}}`})
	if rec.Code != 200 {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	if got := decodeBody(t, rec)["limits"].(map[string]any); got["usd_per_day"] != 3.5 || got["tokens_per_day"] != float64(500000) {
		t.Fatalf("limits: %v", got)
	}
	rec = e.do(req{method: "GET", path: "/api/agent/providers/" + id + "/models", cookie: cookie})
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if pr := list.Models[0].Price; pr == nil || pr.Source != provider.PriceUser || pr.Input != 1 || pr.Date != "2026-12-24" {
		t.Fatalf("user price: %+v", list.Models[0].Price)
	}

	// The provider the sessions use applies the user's price to the usage.
	pv, err := e.s.agentProvider(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pv.Stream(context.Background(), provider.Request{Model: "claude-opus-5-6", MaxTokens: 10}, func(provider.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if res.Usage.Cost == nil || *res.Usage.Cost != 3 || res.Usage.CostSource != provider.PriceUser {
		t.Fatalf("cost with the user's price: %+v", res.Usage)
	}

	// Quota: the Claude API reports none.
	rec = e.do(req{method: "GET", path: "/api/agent/providers/" + id + "/quota", cookie: cookie})
	if rec.Code != 200 || decodeBody(t, rec)["provided"] != false {
		t.Fatalf("quota: %d %s", rec.Code, rec.Body.String())
	}

	// A new wrong key: the check says so, and the models list answers 502 with the code.
	rec = e.do(req{method: "PATCH", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf, body: `{"key":"sk-wrong-key-000000"}`})
	if rec.Code != 200 || decodeBody(t, rec)["state"] != "unchecked" {
		t.Fatalf("new key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "POST", path: "/api/agent/providers/" + id + "/check", origin: origin, cookie: cookie, csrf: csrf})
	if decodeBody(t, rec)["state"] != provider.CodeKeyRefused {
		t.Fatalf("check with a wrong key: %s", rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/agent/providers/" + id + "/models", cookie: cookie})
	if rec.Code != http.StatusBadGateway || errCode(t, rec) != "agent.key_refused" {
		t.Fatalf("models with a wrong key: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/agent/providers", cookie: cookie})
	bodies.WriteString(rec.Body.String())
	if ps := decodeBody(t, rec)["providers"].([]any); len(ps) != 1 || ps[0].(map[string]any)["state"] != provider.CodeKeyRefused {
		t.Fatalf("list: %s", rec.Body.String())
	}

	rec = e.do(req{method: "DELETE", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("remove: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := e.s.secrets.Get(context.Background(), agentKeySecret(id)); err == nil {
		t.Fatal("the key secret stays after the provider is removed")
	}
	if rec := e.do(req{method: "DELETE", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf}); rec.Code != 404 {
		t.Fatalf("remove again: %d", rec.Code)
	}

	// The key is never in an answer, the log or the audit log; it went to the vendor only as a header.
	var auditDump strings.Builder
	rows, _ := e.s.db.R.Query(`SELECT action || target || details FROM audit_log`)
	for rows.Next() {
		var s string
		_ = rows.Scan(&s)
		auditDump.WriteString(s)
	}
	rows.Close()
	for name, data := range map[string]string{"responses": bodies.String(), "logs": e.logs.String(), "audit": auditDump.String()} {
		if strings.Contains(data, agentTestKey) {
			t.Errorf("%s contain the key", name)
		}
	}
	for _, action := range []string{"agent.provider_added", "agent.provider_checked", "agent.provider_changed", "agent.provider_removed"} {
		if !strings.Contains(auditDump.String(), action) {
			t.Errorf("audit lacks %s", action)
		}
	}
	vendor.mu.Lock()
	defer vendor.mu.Unlock()
	if len(vendor.keys) == 0 || vendor.keys[0] != agentTestKey {
		t.Fatalf("vendor saw: %v", vendor.keys)
	}
}

func TestAgentProviderValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	for body, code := range map[string]string{
		`{"kind":"gemini","name":"x","key":"sk-12345678"}`:     "agent.provider_kind_invalid",
		`{"kind":"openai","name":"x\ny","key":"sk-12345678"}`:  "agent.provider_name_invalid",
		`{"kind":"openai","name":"x","key":"short"}`:           "agent.provider_key_invalid",
		`{"kind":"openai","name":"x","key":"has space 12345"}`: "agent.provider_key_invalid",
	} {
		rec := e.do(req{method: "POST", path: "/api/agent/providers", origin: origin, cookie: cookie, csrf: csrf, body: body})
		if rec.Code != 422 || errCode(t, rec) != code {
			t.Errorf("%s: %d %s, want %s", body, rec.Code, rec.Body.String(), code)
		}
	}
	p := addAgentProvider(t, e, cookie, csrf, provider.KindOpenAI, "sk-openai-12345678")
	id := p["id"].(string)
	rec := e.do(req{method: "POST", path: "/api/agent/providers", origin: origin, cookie: cookie, csrf: csrf, body: `{"kind":"opencode","key":"sk-opencode-1234"}`})
	if rec.Code != 201 || decodeBody(t, rec)["name"] != "OpenCode Go" {
		t.Fatalf("a provider without a name is called by its vendor: %d %s", rec.Code, rec.Body.String())
	}
	for body, code := range map[string]string{
		`{"wires":{"gpt-6":"chat"}}`:                            "agent.provider_wire_invalid",
		`{"prices":{"gpt-6":{"input":-1}}}`:                     "agent.provider_price_invalid",
		`{"limits":{"tokens_per_day":-5}}`:                      "agent.provider_limits_invalid",
		`{"prices":{"gpt-6":{"input":1,"date":"not a date!"}}}`: "agent.provider_price_invalid",
	} {
		rec := e.do(req{method: "PATCH", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf, body: body})
		if rec.Code != 422 || errCode(t, rec) != code {
			t.Errorf("%s: %d %s, want %s", body, rec.Code, rec.Body.String(), code)
		}
	}
	if rec := e.do(req{method: "PATCH", path: "/api/agent/providers/ap_missing", origin: origin, cookie: cookie, csrf: csrf, body: `{}`}); rec.Code != 404 {
		t.Fatalf("missing: %d", rec.Code)
	}
	if _, err := e.s.agentProvider(context.Background(), "ap_missing"); err == nil || err.Error() != codeAgentProviderNotFound {
		t.Fatalf("resolver: %v", err)
	}
}

// Without a name a provider is called after its vendor. One account per vendor: a second add of
// the same kind is refused with a code, the first stays as it was.
func TestAgentProviderOnePerVendor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	add := func(kind string) *httptest.ResponseRecorder {
		return e.do(req{method: "POST", path: "/api/agent/providers", origin: origin, cookie: cookie, csrf: csrf,
			body: `{"kind":"` + kind + `","key":"sk-test-12345678"}`})
	}
	var names []string
	for _, kind := range []string{"openai", "anthropic", "opencode"} {
		rec := add(kind)
		var p map[string]any
		if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
			t.Fatalf("add %s: %d %s", kind, rec.Code, rec.Body.String())
		}
		names = append(names, p["name"].(string))
	}
	if strings.Join(names, ", ") != "OpenAI, Anthropic, OpenCode Go" {
		t.Fatalf("names: %v", names)
	}
	for _, kind := range []string{"openai", "anthropic"} {
		if rec := add(kind); rec.Code != 409 || errCode(t, rec) != "agent.provider_exists" {
			t.Fatalf("second %s: %d %s", kind, rec.Code, rec.Body.String())
		}
	}
	var n int
	if err := e.s.db.W.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM agent_providers`).Scan(&n); err != nil || n != 3 {
		t.Fatalf("providers: %d %v", n, err)
	}
	var secretsN int
	if err := e.s.db.W.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM secrets WHERE name LIKE 'agent.provider.%'`).Scan(&secretsN); err != nil || secretsN != 3 {
		t.Fatalf("no key is stored for a refused add: %d %v", secretsN, err)
	}
}

// Two accounts of one vendor from before the rule keep working: listed and resolvable.
func TestAgentProviderEarlierDuplicatesKeepWorking(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	first := addAgentProvider(t, e, cookie, csrf, provider.KindOpenAI, agentTestKey)["id"].(string)
	now := time.Now().UnixMilli()
	if _, err := e.s.db.W.ExecContext(context.Background(), `INSERT INTO agent_providers (id, kind, name, key_hint, created_at, updated_at)
		VALUES ('ap_old', 'openai', 'OpenAI 2', 'sk-…5678', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if err := e.s.secrets.Set(context.Background(), agentKeySecret("ap_old"), agentTestKey); err != nil {
		t.Fatal(err)
	}
	rec := e.do(req{method: "GET", path: "/api/agent/providers", cookie: cookie})
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), first) || !strings.Contains(rec.Body.String(), "ap_old") {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range []string{first, "ap_old"} {
		if _, err := e.s.agentProvider(context.Background(), id); err != nil {
			t.Fatalf("resolve %s: %v", id, err)
		}
	}
}

func TestAgentProviderQuotaAndWiresForOpenCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	newFakeAgentVendor(t, e)
	cookie, csrf := e.login()
	id := addAgentProvider(t, e, cookie, csrf, provider.KindOpenCode, agentTestKey)["id"].(string)
	rec := e.do(req{method: "PATCH", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf, body: `{"wires":{"kimi-k3":"responses"}}`})
	if rec.Code != 200 || decodeBody(t, rec)["wires"].(map[string]any)["kimi-k3"] != "responses" {
		t.Fatalf("wires: %d %s", rec.Code, rec.Body.String())
	}
	rec = e.do(req{method: "GET", path: "/api/agent/providers/" + id + "/quota", cookie: cookie})
	assertNoUnexpectedNulls(t, "opencode quota", "/api/agent/providers/{id}/quota", rec)
	body := decodeBody(t, rec)
	meters, _ := body["meters"].([]any)
	if rec.Code != 200 || body["provided"] != true || len(meters) != 1 || meters[0].(map[string]any)["percent"] != float64(10) {
		t.Fatalf("quota: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAgentProviderCheckRecordsShapesInDevelopmentOnly(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "shapes")
	e := newEnvWith(t, func(c *config.Config) { c.AgentShapes = dir })
	newFakeAgentVendor(t, e)
	cookie, csrf := e.login()
	id := addAgentProvider(t, e, cookie, csrf, provider.KindAnthropic, agentTestKey)["id"].(string)
	// Development mode changes the session cookie, so the handler is called directly.
	e.s.cfg.DevMode = true
	hr := httptest.NewRequest("POST", "/api/agent/providers/"+id+"/check", strings.NewReader(`{"model":"claude-sonnet-5-6"}`))
	hr.Header.Set("Content-Type", "application/json")
	hr.SetPathValue("id", id)
	rec := httptest.NewRecorder()
	e.s.checkAgentProvider(rec, hr)
	if rec.Code != 200 {
		t.Fatalf("check: %d %s", rec.Code, rec.Body.String())
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) < 3 {
		t.Fatalf("shape files: %v", files)
	}
	var all strings.Builder
	sawStream := false
	for _, f := range files {
		data, _ := os.ReadFile(f)
		all.Write(data)
		if strings.Contains(string(data), `"/v1/messages"`) && strings.Contains(string(data), "message_start") {
			sawStream = true
		}
		if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s is readable by others", f)
		}
	}
	for _, value := range []string{agentTestKey, "Claude Opus 5.6", "claude-sonnet-5-6", "Say OK", "1000000"} {
		if strings.Contains(all.String(), value) {
			t.Errorf("a value is in the shape files: %q", value)
		}
	}
	if !sawStream || !strings.Contains(all.String(), "x-api-key") || !strings.Contains(all.String(), "max_input_tokens") {
		t.Fatalf("shapes lack names: %s", all.String())
	}

	// Without development mode nothing is written.
	dir2 := filepath.Join(t.TempDir(), "shapes")
	e2 := newEnvWith(t, func(c *config.Config) { c.AgentShapes = dir2 })
	newFakeAgentVendor(t, e2)
	cookie2, csrf2 := e2.login()
	id2 := addAgentProvider(t, e2, cookie2, csrf2, provider.KindAnthropic, agentTestKey)["id"].(string)
	e2.do(req{method: "POST", path: "/api/agent/providers/" + id2 + "/check", origin: origin, cookie: cookie2, csrf: csrf2})
	if _, err := os.Stat(dir2); !os.IsNotExist(err) {
		t.Fatal("shapes written outside development mode")
	}
}

func TestAgentProviderKeyFollowsKeyRotation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	id := addAgentProvider(t, e, cookie, csrf, provider.KindOpenAI, "sk-openai-rotate-123")["id"].(string)
	newMaster, err := secrets.ParseKey(secrets.GenerateKey())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.s.db.Tx(ctx, func(tx *sql.Tx) error {
		_, err := secrets.RotateTx(ctx, tx, e.s.key, newMaster, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := secrets.NewBox(newMaster, e.s.db.W, e.s.db.R).Get(ctx, agentKeySecret(id))
	if err != nil || got != "sk-openai-rotate-123" {
		t.Fatalf("after rotation: %q %v", got, err)
	}
}

func TestAgentDailyLimitsStopModelCalls(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	vendor := newFakeAgentVendor(t, e)
	cookie, csrf := e.login()
	ctx := context.Background()
	messagesCalls := func() int {
		vendor.mu.Lock()
		defer vendor.mu.Unlock()
		n := 0
		for _, p := range vendor.paths {
			if p == "/v1/messages" {
				n++
			}
		}
		return n
	}
	call := provider.Request{Model: "claude-opus-5-6", MaxTokens: 10}

	// Tokens: the fake answers 1,000,000 in + 1,000,000 out per call.
	id := addAgentProvider(t, e, cookie, csrf, provider.KindAnthropic, agentTestKey)["id"].(string)
	e.do(req2(id, `{"limits":{"tokens_per_day":1000}}`, cookie, csrf))
	pv, _ := e.s.agentProvider(ctx, id)
	if _, err := pv.Stream(ctx, call, func(provider.Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := pv.Stream(ctx, call, func(provider.Event) {}); provider.CodeOf(err) != provider.CodeDailyLimit {
		t.Fatalf("second call over the token limit: %v", err)
	}
	if n := messagesCalls(); n != 1 {
		t.Fatalf("the vendor was called %d times, want 1", n)
	}
	rec := e.do(req{method: "GET", path: "/api/agent/providers", cookie: cookie})
	today := decodeBody(t, rec)["providers"].([]any)[0].(map[string]any)["today"].(map[string]any)
	if today["tokens"] != float64(2_000_000) || today["unpriced_calls"] != float64(0) {
		t.Fatalf("today: %v", today)
	}

	// Money: the user's price makes the call cost $3 (estimated), the limit is $2.50. The same
	// provider (one per vendor), its token limit off and the day's usage cleared.
	id2 := id
	if _, err := e.s.db.W.Exec(`DELETE FROM agent_provider_usage WHERE provider_id = ?`, id); err != nil {
		t.Fatal(err)
	}
	e.do(req2(id2, `{"limits":{"tokens_per_day":0,"usd_per_day":2.5},"prices":{"claude-opus-5-6":{"input":1,"output":2,"cache_read":0,"cache_write":0,"date":"2026-12-24"}}}`, cookie, csrf))
	pv2, _ := e.s.agentProvider(ctx, id2)
	if _, err := pv2.Stream(ctx, call, func(provider.Event) {}); err != nil {
		t.Fatal(err)
	}
	if _, err := pv2.Stream(ctx, call, func(provider.Event) {}); provider.CodeOf(err) != provider.CodeDailyLimit {
		t.Fatalf("second call over the money limit: %v", err)
	}

	// Yesterday's usage does not count.
	if _, err := e.s.db.W.Exec(`UPDATE agent_provider_usage SET day = '2000-01-01' WHERE provider_id = ?`, id2); err != nil {
		t.Fatal(err)
	}
	if _, err := pv2.Stream(ctx, call, func(provider.Event) {}); err != nil {
		t.Fatalf("a new day: %v", err)
	}

	// A session on a provider over its limit ends its turn with the code.
	site := e.createSite(cookie, csrf, "Limit site", "limit.example.com")
	rec = e.do(req{method: "POST", path: "/api/agent/sessions", cookie: cookie, csrf: csrf, origin: origin,
		body: `{"site_id":"` + site + `","provider_id":"` + id + `","model":"claude-opus-5-6"}`})
	sid := decodeBody(t, rec)["id"].(string)
	rec = e.do(req{method: "POST", path: "/api/agent/sessions/" + sid + "/messages", cookie: cookie, csrf: csrf, origin: origin, body: `{"text":"Hello"}`})
	if !strings.Contains(rec.Body.String(), `"errorText":"agent.daily_limit"`) {
		t.Fatalf("turn over the limit:\n%s", rec.Body.String())
	}

	// Removing the provider removes its usage.
	e.do(req{method: "DELETE", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf})
	var n int
	_ = e.s.db.R.QueryRow(`SELECT COUNT(*) FROM agent_provider_usage WHERE provider_id = ?`, id).Scan(&n)
	if n != 0 {
		t.Fatal("usage stays after the provider is removed")
	}
}

func req2(id, body string, cookie *http.Cookie, csrf string) req {
	return req{method: "PATCH", path: "/api/agent/providers/" + id, origin: origin, cookie: cookie, csrf: csrf, body: body}
}

func TestProbeModelPrefersASmallChatModel(t *testing.T) {
	t.Parallel()
	models := []provider.Model{{ID: "gpt-6-luna", Tools: true}, {ID: "gpt-image-3"}, {ID: "gpt-5.6-mini", Tools: true}}
	if got := probeModel(models); got != "gpt-5.6-mini" {
		t.Fatalf("probe: %s", got)
	}
	if got := probeModel(models[:2]); got != "gpt-6-luna" {
		t.Fatalf("probe without a small one: %s", got)
	}
	if got := probeModel([]provider.Model{{ID: "x"}}); got != "" {
		t.Fatalf("no tool model: %q", got)
	}
}

// usageModel answers every call with a fixed usage and error.
type usageModel struct {
	usage provider.Usage
	err   error
}

func (m usageModel) ID() string                                       { return "fake" }
func (m usageModel) Kind() string                                     { return "fake" }
func (m usageModel) Models(context.Context) ([]provider.Model, error) { return nil, nil }
func (m usageModel) Check(context.Context) error                      { return nil }
func (m usageModel) Quota(context.Context) ([]provider.Meter, error) {
	return nil, provider.ErrNotProvided
}
func (m usageModel) Stream(context.Context, provider.Request, func(provider.Event)) (provider.Result, error) {
	return provider.Result{Usage: m.usage}, m.err
}

// A stopped call counts with what the vendor reported until then; a call without any usage adds
// nothing (not even an unpriced call).
func TestAgentUsageCountsAStoppedCall(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	stopped := &pricedProvider{Provider: usageModel{usage: provider.Usage{Input: 50}, err: context.Canceled},
		prices: map[string]agentPrice{"m": {Input: 10, Output: 10, Date: "2026-12-24"}}, s: e.s}
	if _, err := stopped.Stream(ctx, provider.Request{Model: "m"}, func(provider.Event) {}); err == nil {
		t.Fatal("the stopped call reported no error")
	}
	u, err := e.s.agentUsageToday(ctx, "fake")
	if err != nil || u.Tokens != 50 || u.USD != 50*10/1e6 || u.UnpricedCalls != 0 {
		t.Fatalf("usage of the stopped call: %+v %v", u, err)
	}
	empty := &pricedProvider{Provider: usageModel{err: errors.New("refused before the stream")}, s: e.s}
	if _, err := empty.Stream(ctx, provider.Request{Model: "m"}, func(provider.Event) {}); err == nil {
		t.Fatal("no error")
	}
	if u2, _ := e.s.agentUsageToday(ctx, "fake"); u2 != u {
		t.Fatalf("a call without usage changed the count: %+v", u2)
	}
}
