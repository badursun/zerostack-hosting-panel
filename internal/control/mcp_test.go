package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
)

// mcpTransport sends the SDK client's requests straight to the panel handler, on the panel host,
// with a bearer token and optional extra headers.
type mcpTransport struct {
	h      http.Handler
	token  string
	header map[string]string
}

func (t *mcpTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = panelHost
	r.RemoteAddr = "192.0.2.7:4000"
	if t.token != "" {
		r.Header.Set("Authorization", "Bearer "+t.token)
	}
	for k, v := range t.header {
		r.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	t.h.ServeHTTP(rec, r)
	res := rec.Result()
	res.Request = r
	return res, nil
}

// mcpClient connects an MCP client with a token.
func mcpClient(t *testing.T, h http.Handler, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   "https://" + panelHost + "/mcp",
		HTTPClient: &http.Client{Transport: &mcpTransport{h: h, token: token}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { session.Close() })
	return session
}

type mcpTokenAnswer struct {
	Token    mcpTokenView `json:"token"`
	Secret   string       `json:"secret"`
	Endpoint string       `json:"endpoint"`
}

func createMCPToken(t *testing.T, e *env, cookie *http.Cookie, csrf, body string) mcpTokenAnswer {
	t.Helper()
	rec := e.do(req{method: "POST", path: "/api/mcp/tokens", cookie: cookie, csrf: csrf, origin: origin, body: body})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token: %d %s", rec.Code, rec.Body.String())
	}
	var out mcpTokenAnswer
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// callTool calls a tool and returns its JSON answer, or the error code of a refused call.
func callTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (map[string]any, string) {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("%s: answer %q", name, text)
	}
	if res.IsError {
		e, _ := out["error"].(map[string]any)
		code, _ := e["code"].(string)
		return nil, code
	}
	return out, ""
}

type auditRow struct{ actor, action, target, result, details string }

func auditRows(t *testing.T, e *env, prefix string) []auditRow {
	t.Helper()
	rows, err := e.s.db.R.Query(`SELECT actor, action, target, result, details FROM audit_log WHERE action LIKE ? ORDER BY id`, prefix+"%")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.actor, &r.action, &r.target, &r.result, &r.details); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func TestMCPTokenAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	siteID := e.createSite(cookie, csrf, "Tokens", "tokens.example.com")

	made := createMCPToken(t, e, cookie, csrf, `{"name":" Laptop ","scopes":["publish"],"sites":["`+siteID+`"],"expires_in_days":90}`)
	if !strings.HasPrefix(made.Secret, "zs_mcp_"+made.Token.ID+"_") || len(made.Secret) != len("zs_mcp_")+12+1+64 {
		t.Fatalf("secret %q for id %q", made.Secret, made.Token.ID)
	}
	if made.Endpoint != "https://"+panelHost+"/mcp" || made.Token.Name != "Laptop" {
		t.Fatalf("endpoint %q name %q", made.Endpoint, made.Token.Name)
	}
	if !slices.Equal(made.Token.Scopes, []string{"read", "publish"}) || !slices.Equal(made.Token.Sites, []string{siteID}) {
		t.Fatalf("scopes %v sites %v", made.Token.Scopes, made.Token.Sites)
	}
	if made.Token.ExpiresAt == nil || time.Until(time.UnixMilli(*made.Token.ExpiresAt)) < 89*24*time.Hour {
		t.Fatalf("expires_at %v", made.Token.ExpiresAt)
	}
	never := createMCPToken(t, e, cookie, csrf, `{"name":"Desktop","scopes":["read","content","publish","lifecycle"],"sites":[],"expires_in_days":null}`)
	if never.Token.ExpiresAt != nil || len(never.Token.Sites) != 0 {
		t.Fatalf("never: %+v", never.Token)
	}

	for body, code := range map[string]string{
		`{"name":"","scopes":["read"]}`:                                "mcp.token.name_required",
		`{"name":"Laptop","scopes":["read"]}`:                          "mcp.token.name_taken",
		`{"name":"` + strings.Repeat("x", 61) + `","scopes":["read"]}`: "mcp.token.name_too_long",
		`{"name":"Admin","scopes":["admin"]}`:                          "mcp.token.scope_invalid",
		`{"name":"Long","scopes":["read"],"expires_in_days":366}`:      "mcp.token.expiry_invalid",
		`{"name":"Short","scopes":["read"],"expires_in_days":0}`:       "mcp.token.expiry_invalid",
		`{"name":"Other","scopes":["read"],"sites":["s_missing"]}`:     "mcp.token.site_not_found",
	} {
		rec := e.do(req{method: "POST", path: "/api/mcp/tokens", cookie: cookie, csrf: csrf, origin: origin, body: body})
		if rec.Code < 400 || errCode(t, rec) != code {
			t.Errorf("%s: %d %s, want %s", body, rec.Code, rec.Body.String(), code)
		}
	}
	// Without a session the token API is closed, like every other panel route.
	if rec := e.do(req{method: "GET", path: "/api/mcp/tokens"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", rec.Code)
	}

	rec := e.do(req{method: "GET", path: "/api/mcp/tokens", cookie: cookie})
	if rec.Code != 200 || strings.Contains(rec.Body.String(), made.Secret[len(made.Secret)-64:]) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Endpoint string         `json:"endpoint"`
		Tokens   []mcpTokenView `json:"tokens"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Tokens) != 2 || list.Tokens[0].Hint != "zs_mcp_"+made.Token.ID+"_…" || list.Tokens[0].State != "active" {
		t.Fatalf("list: %+v %v", list, err)
	}

	if rec := e.do(req{method: "DELETE", path: "/api/mcp/tokens/" + made.Token.ID, cookie: cookie, csrf: csrf, origin: origin}); rec.Code != 200 {
		t.Fatalf("revoke: %d %s", rec.Code, rec.Body.String())
	}
	if rec := e.do(req{method: "DELETE", path: "/api/mcp/tokens/" + made.Token.ID, cookie: cookie, csrf: csrf, origin: origin}); errCode(t, rec) != "mcp.token.not_found" {
		t.Fatalf("revoke twice: %d %s", rec.Code, rec.Body.String())
	}
	actions := []string{}
	for _, r := range auditRows(t, e, "mcp.token") {
		actions = append(actions, r.action+" "+r.result)
	}
	if !slices.Contains(actions, "mcp.token_created ok") || !slices.Contains(actions, "mcp.token_revoked ok") {
		t.Fatalf("audit: %v", actions)
	}
	for _, r := range auditRows(t, e, "mcp.token_created") {
		if strings.Contains(r.details, made.Secret[len(made.Secret)-64:]) {
			t.Fatal("secret in the audit log")
		}
	}
}

func TestMCPRefusesWithoutAValidToken(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	ok := createMCPToken(t, e, cookie, csrf, `{"name":"Valid","scopes":["read"]}`)
	revoked := createMCPToken(t, e, cookie, csrf, `{"name":"Revoked","scopes":["read"]}`)
	expiring := createMCPToken(t, e, cookie, csrf, `{"name":"Expiring","scopes":["read"],"expires_in_days":1}`)
	e.do(req{method: "DELETE", path: "/api/mcp/tokens/" + revoked.Token.ID, cookie: cookie, csrf: csrf, origin: origin})
	now := time.Now()
	e.s.now = func() time.Time { return now.Add(25 * time.Hour) }

	initialize := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	post := func(token string, headers map[string]string) *httptest.ResponseRecorder {
		h := map[string]string{"Accept": "application/json, text/event-stream", "Content-Type": "application/json"}
		if token != "" {
			h["Authorization"] = "Bearer " + token
		}
		for k, v := range headers {
			h[k] = v
		}
		return e.do(req{method: "POST", path: "/mcp", body: initialize, headers: h})
	}
	wrongSecret := ok.Secret[:len(ok.Secret)-1] + "0"
	if wrongSecret == ok.Secret {
		wrongSecret = ok.Secret[:len(ok.Secret)-1] + "1"
	}
	for name, token := range map[string]string{
		"missing": "", "garbage": "nonsense", "wrong secret": wrongSecret,
		"revoked": revoked.Secret, "expired": expiring.Secret, "cookie only": "",
	} {
		rec := post(token, nil)
		if rec.Code != http.StatusUnauthorized || errCode(t, rec) != "mcp.unauthorized" || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	// A session cookie is not a token.
	if rec := e.do(req{method: "POST", path: "/mcp", body: initialize, cookie: cookie, headers: map[string]string{"Content-Type": "application/json"}}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("cookie: %d", rec.Code)
	}
	// A browser page of another site cannot drive it, even with the token.
	if rec := post(ok.Secret, map[string]string{"Origin": "https://evil.example.org"}); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", rec.Code)
	}
	if rec := post(ok.Secret, map[string]string{"Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d", rec.Code)
	}
	if rec := post(ok.Secret, nil); rec.Code != http.StatusOK {
		t.Fatalf("valid token: %d %s", rec.Code, rec.Body.String())
	}
	// The panel host only, like every route.
	if rec := e.do(req{method: "POST", path: "/mcp", host: "site.example.com", body: initialize, headers: map[string]string{"Authorization": "Bearer " + ok.Secret}}); rec.Code != http.StatusNotFound {
		t.Fatalf("other host: %d", rec.Code)
	}
	denied := auditRows(t, e, "mcp.auth")
	if len(denied) == 0 || denied[0].result != audit.Denied {
		t.Fatalf("refused tokens not audited: %+v", denied)
	}
	for _, r := range denied {
		if strings.Contains(r.details, ok.Secret[len(ok.Secret)-64:]) {
			t.Fatal("token in the audit log")
		}
	}
	// Last use is shown in the panel.
	var last *int64
	var ip string
	if err := e.s.db.R.QueryRow(`SELECT last_used_at, last_used_ip FROM mcp_tokens WHERE id = ?`, ok.Token.ID).Scan(&last, &ip); err != nil || last == nil || ip == "" {
		t.Fatalf("last use: %v %q %v", last, ip, err)
	}
}

func TestMCPReadToolsKeepToTheTokensSites(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	mine := createZipSite(t, e, cookie, csrf, "Mine", "mine.example.com", map[string]string{
		"index.html": "<h1>Opening hours</h1>\n<p>Monday to Friday</p>", "about.html": "<p>About us</p>", "logo.png": "\x89PNG",
	})
	other := e.createSite(cookie, csrf, "Other", "other.example.com")
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Scoped","scopes":["read"],"sites":["`+mine+`"]}`)
	session := mcpClient(t, e.h, tok.Secret)

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
	}
	slices.Sort(names)
	// A read-only token lists the read tools only.
	want := []string{"confirmation_status", "holding_get", "job_status", "list_files", "list_releases", "list_sites", "read_file", "redirects_get", "search", "site_report", "site_status"}
	if !slices.Equal(names, want) {
		t.Fatalf("tools %v, want %v", names, want)
	}

	sites, code := callTool(t, session, "list_sites", nil)
	list, _ := sites["sites"].([]any)
	if code != "" || len(list) != 1 || list[0].(map[string]any)["id"] != mine {
		t.Fatalf("list_sites: %v %s", sites, code)
	}
	status, code := callTool(t, session, "site_status", map[string]any{"site": mine})
	if code != "" || status["site"].(map[string]any)["name"] != "Mine" {
		t.Fatalf("site_status: %v %s", status, code)
	}
	files, code := callTool(t, session, "list_files", map[string]any{"site": mine})
	if code != "" || len(files["files"].([]any)) != 3 {
		t.Fatalf("list_files: %v %s", files, code)
	}
	paged, _ := callTool(t, session, "list_files", map[string]any{"site": mine, "limit": 2})
	if len(paged["files"].([]any)) != 2 || paged["more"] != true {
		t.Fatalf("paged: %v", paged)
	}
	text, code := callTool(t, session, "read_file", map[string]any{"site": mine, "path": "/index.html"})
	if code != "" || !strings.Contains(text["content"].(string), "Opening hours") {
		t.Fatalf("read_file: %v %s", text, code)
	}
	if _, code := callTool(t, session, "read_file", map[string]any{"site": mine, "path": "/logo.png"}); code != "files.not_text" {
		t.Fatalf("binary file: %s", code)
	}
	hits, code := callTool(t, session, "search", map[string]any{"site": mine, "query": "monday"})
	hitList, _ := hits["hits"].([]any)
	if code != "" || len(hitList) != 1 || hitList[0].(map[string]any)["path"] != "/index.html" || hitList[0].(map[string]any)["line"] != float64(2) {
		t.Fatalf("search: %v %s", hits, code)
	}
	for _, tool := range []string{"list_releases", "job_status", "site_report"} {
		if out, code := callTool(t, session, tool, map[string]any{"site": mine}); code != "" || len(out) == 0 {
			t.Fatalf("%s: %v %s", tool, out, code)
		}
	}

	// Another site: refused before anything runs, and the refusal is in the audit log.
	for tool, extra := range map[string]map[string]any{
		"site_status": nil, "list_files": nil, "read_file": {"path": "/index.html"}, "search": {"query": "zip"},
		"list_releases": nil, "job_status": nil, "site_report": nil,
	} {
		args := map[string]any{"site": other}
		for k, v := range extra {
			args[k] = v
		}
		if _, code := callTool(t, session, tool, args); code != "mcp.site_not_allowed" {
			t.Errorf("%s on another site: %q", tool, code)
		}
	}
	rows := auditRows(t, e, "mcp:")
	var okRows, denied int
	for _, r := range rows {
		if r.actor != "mcp:Scoped" || !strings.Contains(r.details, `"via":"mcp"`) || !strings.Contains(r.details, tok.Token.ID) {
			t.Fatalf("audit row %+v", r)
		}
		switch r.result {
		case audit.OK:
			okRows++
		case audit.Denied:
			denied++
			if r.target != other {
				t.Fatalf("denied row target %q", r.target)
			}
		}
	}
	if okRows != 9 || denied != 7 || len(rows) != 17 { // and the refused binary file, failed
		t.Fatalf("audit: %d ok, %d denied of %d", okRows, denied, len(rows))
	}
}

// A tool that needs a scope the token lacks is refused before it runs.
func TestMCPToolNeedsItsScope(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Reader","scopes":["read"]}`)
	server := e.s.mcpServer(mcpScopes)
	ran := false
	addMCPTool(e.s, mcpToolset{server: server, scopes: mcpScopes}, mcpTool[mcpSiteIn]{
		name: "probe_write", scope: scopeContent,
		run: func(context.Context, *mcpPrincipal, mcpSiteIn) (any, error) { ran = true; return map[string]any{}, nil },
	})
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := e.s.verifyMCPToken(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), "192.0.2.7")
		if err != nil {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), mcpPrincipalKey, p)))
	})
	session := mcpClient(t, h, tok.Secret)
	if _, code := callTool(t, session, "probe_write", map[string]any{"site": "s_any"}); code != "mcp.scope_missing" || ran {
		t.Fatalf("code %q ran %v", code, ran)
	}
	rows := auditRows(t, e, "mcp:probe_write")
	if len(rows) != 1 || rows[0].result != audit.Denied {
		t.Fatalf("audit %+v", rows)
	}
}

func TestMCPRateLimit(t *testing.T) {
	t.Parallel()
	var l mcpLimiter
	now := time.Unix(1_800_000_000, 0)
	var held []func()
	for i := range mcpConcurrentMax {
		done, _ := l.take("a", now)
		if done == nil {
			t.Fatalf("call %d refused", i)
		}
		held = append(held, done)
	}
	if done, retry := l.take("a", now); done != nil || retry <= 0 {
		t.Fatal("eleventh concurrent call allowed")
	}
	if done, _ := l.take("b", now); done == nil {
		t.Fatal("another token is limited too")
	}
	for _, done := range held {
		done()
	}
	for i := mcpConcurrentMax; i < mcpCallsPerMin; i++ {
		done, _ := l.take("a", now)
		if done == nil {
			t.Fatalf("call %d refused", i)
		}
		done()
	}
	if done, retry := l.take("a", now); done != nil || retry <= 0 || retry > 2*time.Second {
		t.Fatalf("61st call in a minute: retry %v", retry)
	}
	if done, _ := l.take("a", now.Add(2*time.Second)); done == nil {
		t.Fatal("the bucket does not refill")
	}
}

func TestMCPRateLimitAnswers429(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Busy","scopes":["read"]}`)
	now := time.Now()
	e.s.now = func() time.Time { return now }
	for range mcpCallsPerMin {
		done, _ := e.s.mcpLimits.take(tok.Token.ID, now)
		done()
	}
	rec := e.do(req{method: "POST", path: "/mcp", body: `{}`, headers: map[string]string{"Authorization": "Bearer " + tok.Secret, "Content-Type": "application/json"}})
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || errCode(t, rec) != "mcp.rate_limited" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestMCPAnswersCarryNoSecrets(t *testing.T) {
	t.Parallel()
	in := map[string]any{
		"site": map[string]any{"name": "x", "webhook_secret": "s1", "source": map[string]any{"deploy_token": "t", "branch": "main"}},
		"list": []any{map[string]any{"password": "p", "api_key": "k", "access_key_id": "a", "path": "/x"}},
	}
	out, _ := json.Marshal(withoutSecrets(in))
	for _, leaked := range []string{"s1", `"t"`, `"p"`, `"k"`, `"a"`} {
		if strings.Contains(string(out), leaked) {
			t.Fatalf("%s left in %s", leaked, out)
		}
	}
	if !strings.Contains(string(out), `"branch":"main"`) || !strings.Contains(string(out), `"path":"/x"`) {
		t.Fatalf("too much removed: %s", out)
	}
}

func TestMCPRefusesALargeRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Large","scopes":["read"]}`)
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":{"site":"x","query":"` + strings.Repeat("a", mcpBodyMax) + `"}}}`
	rec := e.do(req{method: "POST", path: "/mcp", body: body, headers: map[string]string{
		"Authorization": "Bearer " + tok.Secret, "Accept": "application/json, text/event-stream", "MCP-Protocol-Version": "2025-06-18",
	}})
	if rec.Code < 400 || rec.Code >= 500 {
		t.Fatalf("large request: %d %s", rec.Code, rec.Body.String())
	}
}
