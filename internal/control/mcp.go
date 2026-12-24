package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/badursun/zerostack-hosting-panel/internal/audit"
	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/publish"
)

// The MCP endpoint (ADR-0027): POST /mcp on the panel host, MCP streamable HTTP without sessions
// and with JSON answers, a bearer token per client. Each tool is a thin layer over a handler of
// the panel's own route table, called in process: validation, limits and results stay in one
// place. Tools check the token's scope and site list first; every call, refused ones too, is in
// the audit log as mcp:<tool> by mcp:<token name>.

const (
	mcpBodyMax       = 28 << 20        // a JSON-RPC request: a 20 MB ZIP in base64 is the largest argument
	mcpAnswerMax     = 4 << 20         // what one handler may answer before the tool refuses it
	mcpCallsPerMin   = 60              // per token
	mcpConcurrentMax = 10              // per token
	mcpCallTimeout   = 5 * time.Minute // a whole-site replace or a Git deploy runs within the call
	mcpListMax       = 500             // entries per page of list tools
)

// mcpLimiter keeps the per-token rate (a bucket of 60 refilled over a minute) and concurrency.
type mcpLimiter struct {
	mu      sync.Mutex
	buckets map[string]*mcpBucket
}

type mcpBucket struct {
	tokens  float64
	at      time.Time
	running int
}

// take reserves one call; done gives the concurrency slot back. retry is set when refused.
func (l *mcpLimiter) take(id string, now time.Time) (done func(), retry time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = map[string]*mcpBucket{}
	}
	b := l.buckets[id]
	if b == nil {
		b = &mcpBucket{tokens: mcpCallsPerMin, at: now}
		l.buckets[id] = b
	}
	b.tokens = min(mcpCallsPerMin, b.tokens+now.Sub(b.at).Minutes()*mcpCallsPerMin)
	b.at = now
	if b.tokens < 1 {
		return nil, time.Duration((1 - b.tokens) / mcpCallsPerMin * float64(time.Minute))
	}
	if b.running >= mcpConcurrentMax {
		return nil, time.Second
	}
	b.tokens--
	b.running++
	return func() {
		l.mu.Lock()
		b.running--
		l.mu.Unlock()
	}, 0
}

// mcpHandler is POST /mcp: same-origin rules, bearer token, limits, then the MCP server.
func (s *Server) mcpHandler() http.Handler {
	inner := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server { return s.mcpServer(mcpPrincipalFrom(r.Context()).Scopes) },
		// The SDK's own DNS rebinding guard accepts only "localhost" as Host on a loopback
		// listener, which refuses control behind a local Caddy or Traefik. It is replaced by the
		// panel's own check: the Host must be the configured panel host (below, and the host
		// lock of every route before it), and Origin and Sec-Fetch-Site are checked.
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, DisableLocalhostProtection: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.addressedToPanel(r) {
			writeError(w, http.StatusForbidden, "request.host", nil)
			return
		}
		// No cookie is read here, so no CSRF; a browser page elsewhere still must not reach it.
		if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
			writeError(w, http.StatusForbidden, "request.origin", nil)
			return
		}
		if r.Header.Get("Origin") != "" && !s.originAllowed(r) {
			writeError(w, http.StatusForbidden, "request.origin", nil)
			return
		}
		raw, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		ip := s.clientIP(r)
		p, err := s.verifyMCPToken(r.Context(), strings.TrimSpace(raw), ip)
		if err != nil {
			if !errors.Is(err, errMCPToken) {
				s.writeInternal(w, r, err)
				return
			}
			reason := "token"
			if !ok {
				reason = "missing"
			}
			if aerr := s.recordThrottledAudit(r.Context(), audit.Entry{Actor: "anonymous", IP: ip, Action: "mcp.auth",
				Result: audit.Denied, Details: map[string]any{"reason": reason}}, true); aerr != nil {
				s.log.Error("audit write failed", "action", "mcp.auth", "error", aerr)
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="zerostack"`)
			writeError(w, http.StatusUnauthorized, "mcp.unauthorized", nil)
			return
		}
		done, retry := s.mcpLimits.take(p.ID, s.nowTime())
		if done == nil {
			w.Header().Set("Retry-After", strconv.Itoa(max(1, int(retry.Round(time.Second)/time.Second))))
			writeError(w, http.StatusTooManyRequests, "mcp.rate_limited", nil)
			return
		}
		defer done()
		extendDeadlines(w) // the server's deadlines are for the panel's short requests
		r.Body = http.MaxBytesReader(w, r.Body, mcpBodyMax)
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), mcpPrincipalKey, p), mcpCallTimeout)
		defer cancel()
		inner.ServeHTTP(w, r.WithContext(ctx))
	})
}

// recordMCP writes the audit entry of one tool call.
func (s *Server) recordMCP(ctx context.Context, p *mcpPrincipal, tool, site, result string, details map[string]any) {
	if details == nil {
		details = map[string]any{}
	}
	details["via"] = "mcp"
	details["token"] = p.ID
	e := audit.Entry{At: s.nowTime(), Actor: "mcp:" + p.Name, IP: p.IP, Action: "mcp:" + tool, Target: site, Result: result, Details: details}
	if err := s.audit.Record(ctx, e); err != nil {
		s.log.Error("audit write failed", "action", e.Action, "error", err)
	}
}

// mcpRefusal is a tool answer the client can act on: an error code, as the panel API gives.
type mcpRefusal struct {
	Code   string
	Params map[string]any
}

func (e *mcpRefusal) Error() string { return e.Code }

func refuseMCP(code string, params map[string]any) error {
	return &mcpRefusal{Code: code, Params: params}
}

// mcpCall runs one handler of the panel in process, as the token's principal, and decodes its
// JSON answer. A 4xx answer becomes a refusal with the handler's error code.
func (s *Server) mcpCall(ctx context.Context, h http.HandlerFunc, method, path string, pathValues map[string]string, query url.Values) (map[string]any, error) {
	return s.mcpCallBody(ctx, h, method, path, pathValues, query, nil, "")
}

// mcpCallJSON is mcpCall with a JSON body.
func (s *Server) mcpCallJSON(ctx context.Context, h http.HandlerFunc, method, path string, pathValues map[string]string, query url.Values, body any) (map[string]any, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return s.mcpCallBody(ctx, h, method, path, pathValues, query, bytes.NewReader(b), "application/json")
}

func (s *Server) mcpCallBody(ctx context.Context, h http.HandlerFunc, method, path string, pathValues map[string]string, query url.Values, body io.Reader, contentType string) (map[string]any, error) {
	target := path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	p := mcpPrincipalFrom(ctx)
	if p != nil {
		// Releases made by this call name the token (ADR-0027).
		ctx = publish.WithActor(ctx, "mcp:"+p.Name)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if p != nil {
		req.RemoteAddr = p.IP
	}
	for k, v := range pathValues {
		req.SetPathValue(k, v)
	}
	rec := &mcpRecorder{header: http.Header{}}
	h(rec, req)
	if rec.over {
		return nil, refuseMCP("mcp.answer_too_large", map[string]any{"max": mcpAnswerMax})
	}
	return rec.answer(method + " " + path)
}

// answer decodes a handler's answer held by the recorder: its JSON, or its refusal.
func (rec *mcpRecorder) answer(what string) (map[string]any, error) {
	var out map[string]any
	if err := json.Unmarshal(rec.body.Bytes(), &out); err != nil {
		return nil, fmt.Errorf("mcp: %s answered %d without JSON", what, rec.status())
	}
	if rec.status() >= 400 {
		var apiErr struct {
			Error apiError `json:"error"`
		}
		_ = json.Unmarshal(rec.body.Bytes(), &apiErr)
		if rec.status() >= 500 || apiErr.Error.Code == "" {
			return nil, fmt.Errorf("mcp: %s answered %d %s", what, rec.status(), apiErr.Error.Code)
		}
		return nil, refuseMCP(apiErr.Error.Code, apiErr.Error.Params)
	}
	return withoutSecrets(out).(map[string]any), nil
}

// mcpRecorder keeps a handler's answer in memory, up to mcpAnswerMax.
type mcpRecorder struct {
	header http.Header
	code   int
	body   bytes.Buffer
	over   bool
}

func (r *mcpRecorder) Header() http.Header { return r.header }
func (r *mcpRecorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
}

func (r *mcpRecorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	if r.body.Len()+len(b) > mcpAnswerMax {
		r.over = true
		return 0, errors.New("mcp: answer too large")
	}
	return r.body.Write(b)
}

func (r *mcpRecorder) status() int {
	if r.code == 0 {
		return http.StatusOK
	}
	return r.code
}

// withoutSecrets drops every field whose name says it holds a secret, at any depth: no tool
// answer carries one even if a handler grows such a field later.
func withoutSecrets(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if secretField(k) {
				delete(v, k)
				continue
			}
			v[k] = withoutSecrets(x)
		}
		return v
	case []any:
		for i, x := range v {
			v[i] = withoutSecrets(x)
		}
		return v
	}
	return v
}

func secretField(name string) bool {
	n := strings.ToLower(name)
	for _, word := range []string{"secret", "token", "password", "private_key", "api_key", "access_key"} {
		if strings.Contains(n, word) {
			return true
		}
	}
	return false
}

// mcpTool is the shape of every tool: the scope it needs, whether it acts on one site, whether
// it changes what a site serves (then a token with confirm_publish waits for the administrator),
// and what it does once all of that is checked.
type mcpTool[In any] struct {
	name, scope, description string
	site                     func(In) string // nil: not about one site
	publishes                bool
	run                      func(ctx context.Context, p *mcpPrincipal, in In) (any, error)
}

// mcpRunner runs a tool from stored arguments: a call confirmed in the panel.
type mcpRunner struct {
	scope     string
	site      func(json.RawMessage) string
	run       func(ctx context.Context, p *mcpPrincipal, args json.RawMessage) (any, error)
	publishes bool
}

// mcpToolset is an MCP server being filled with the tools of some scopes: a token only lists the
// tools it may call.
type mcpToolset struct {
	server *mcp.Server
	scopes []string
}

func addMCPTool[In any](s *Server, server mcpToolset, t mcpTool[In]) {
	s.mcpRunnersMu.Lock()
	if s.mcpRunners == nil {
		s.mcpRunners = map[string]mcpRunner{}
	}
	s.mcpRunners[t.name] = mcpRunner{
		scope: t.scope, publishes: t.publishes,
		site: func(raw json.RawMessage) string {
			var in In
			if t.site == nil || json.Unmarshal(raw, &in) != nil {
				return ""
			}
			return t.site(in)
		},
		run: func(ctx context.Context, p *mcpPrincipal, raw json.RawMessage) (any, error) {
			var in In
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			return t.run(ctx, p, in)
		},
	}
	s.mcpRunnersMu.Unlock()
	if !slices.Contains(server.scopes, t.scope) {
		return
	}
	annotations := &mcp.ToolAnnotations{ReadOnlyHint: t.scope == scopeRead}
	if t.scope != scopeRead {
		annotations.DestructiveHint = &t.publishes
	}
	mcp.AddTool(server.server, &mcp.Tool{Name: t.name, Description: t.description, Annotations: annotations},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			p := mcpPrincipalFrom(ctx)
			if p == nil {
				return nil, nil, errors.New("mcp: no principal")
			}
			site := ""
			if t.site != nil {
				site = t.site(in)
			}
			err := mcpAllowed(p, t.scope, t.site != nil, site)
			var out any
			details := map[string]any{}
			switch {
			case err != nil:
			case t.publishes && p.ConfirmPublish:
				// The administrator confirms it in the panel; the client asks again with
				// confirmation_status.
				var id string
				id, err = s.queueMCPConfirmation(ctx, p, t.name, site, in)
				out, details["confirmation"] = map[string]any{"status": "waiting_for_confirmation", "confirmation": id}, id
			default:
				out, err = t.run(ctx, p, in)
			}
			return s.finishMCPCall(ctx, p, t.name, site, details, out, err)
		})
}

// mcpAllowed checks a token's scope and site list for one call.
func mcpAllowed(p *mcpPrincipal, scope string, needsSite bool, site string) error {
	switch {
	case !p.has(scope):
		return refuseMCP("mcp.scope_missing", map[string]any{"scope": scope})
	case needsSite && site == "":
		return refuseMCP("mcp.site_required", nil)
	case needsSite && !p.allows(site):
		return refuseMCP("mcp.site_not_allowed", map[string]any{"site": site})
	}
	return nil
}

// finishMCPCall audits a call and turns its outcome into the tool answer.
func (s *Server) finishMCPCall(ctx context.Context, p *mcpPrincipal, tool, site string, details map[string]any, out any, err error) (*mcp.CallToolResult, any, error) {
	var refusal *mcpRefusal
	switch {
	case err == nil:
		s.recordMCP(ctx, p, tool, site, audit.OK, details)
		return nil, out, nil
	case errors.As(err, &refusal):
		result := audit.Failed
		if strings.HasPrefix(refusal.Code, "mcp.scope") || strings.HasPrefix(refusal.Code, "mcp.site_not") {
			result = audit.Denied
		}
		details["error"] = refusal.Code
		s.recordMCP(ctx, p, tool, site, result, details)
		return mcpErrorResult(refusal), nil, nil
	default:
		details["error"] = "internal"
		s.recordMCP(ctx, p, tool, site, audit.Failed, details)
		s.log.Error("mcp tool failed", "tool", tool, "error", err)
		return mcpErrorResult(&mcpRefusal{Code: "internal"}), nil, nil
	}
}

// mcpErrorResult answers a refused call as a tool error the model can read.
func mcpErrorResult(r *mcpRefusal) *mcp.CallToolResult {
	body, _ := json.Marshal(map[string]apiError{"error": {Code: r.Code, Params: r.Params}})
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: string(body)}}}
}

// mcpServer is the MCP server for tokens with these scopes, made once per set of scopes.
func (s *Server) mcpServer(scopes []string) *mcp.Server {
	key := strings.Join(scopes, ",")
	s.mcpServersMu.Lock()
	defer s.mcpServersMu.Unlock()
	if server, ok := s.mcpServers[key]; ok {
		return server
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "zerostack", Title: "ZeroStack", Version: buildinfo.Version}, &mcp.ServerOptions{
		Instructions: "Tools of one ZeroStack panel: static sites, their files, releases, jobs and reports. " +
			"Every change is published as a new release that can be rolled back. " +
			"Errors come as {\"error\":{\"code\":…}}; mcp.scope_missing and mcp.site_not_allowed mean the token does not allow the call; " +
			"a call answered with waiting_for_confirmation runs once the administrator confirms it in the panel (see confirmation_status).",
	})
	set := mcpToolset{server: server, scopes: scopes}
	s.addMCPReadTools(set)
	s.addMCPWriteTools(set)
	if s.mcpServers == nil {
		s.mcpServers = map[string]*mcp.Server{}
	}
	s.mcpServers[key] = server
	return server
}

// page returns one page of a list and whether more follow.
func page[T any](list []T, offset, limit int) ([]T, bool) {
	if limit <= 0 || limit > mcpListMax {
		limit = mcpListMax
	}
	offset = max(0, min(offset, len(list)))
	end := min(len(list), offset+limit)
	return list[offset:end], end < len(list)
}

// filterSites keeps the entries of a list whose "id" the token may see.
func filterSites(p *mcpPrincipal, list []any, key string) []any {
	return slices.DeleteFunc(list, func(x any) bool {
		m, ok := x.(map[string]any)
		id, _ := m[key].(string)
		return !ok || !p.allows(id)
	})
}
