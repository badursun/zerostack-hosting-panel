package control

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/badursun/zerostack-hosting-panel/internal/mcpbridge"
)

// The stdio bridge against the real panel over a real connection: a stdio client lists sites
// with a read token, the call is audited like any MCP call, and a revoked token stops the
// bridge. The panel listens on loopback here, as behind a local Caddy or Traefik.
func TestMCPStdioBridgeAgainstThePanel(t *testing.T) {
	e := newEnv(t)
	cookie, csrf := e.login()
	e.createSite(cookie, csrf, "Bridge", "bridge.example.com")
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Stdio","scopes":["read"]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = panelHost
		e.h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	run := func(token string) (*mcp.ClientSession, chan error, error) {
		toBridge, clientOut := io.Pipe()
		clientIn, fromBridge := io.Pipe()
		b := &mcpbridge.Bridge{URL: srv.URL + "/mcp", Token: token}
		done := make(chan error, 1)
		go func() {
			err := b.Run(context.Background(), toBridge, fromBridge)
			fromBridge.Close()
			toBridge.Close()
			done <- err
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "stdio", Version: "1"}, nil).Connect(ctx, &mcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
		return cs, done, err
	}

	cs, done, err := run(tok.Secret)
	if err != nil {
		t.Fatalf("connect through the bridge: %v", err)
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_sites", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_sites: %+v %v", res, err)
	}
	text := ""
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text += tc.Text
		}
	}
	if !strings.Contains(text, "bridge.example.com") {
		t.Fatalf("list_sites answer: %s", text)
	}
	cs.Close()
	if err := <-done; err != nil {
		t.Fatalf("bridge ended with %v", err)
	}
	found := false
	for _, r := range auditRows(t, e, "mcp:list_sites") {
		found = found || r.result == "ok"
	}
	if !found {
		t.Fatal("the call through the bridge is not in the audit log")
	}

	// Revoked: the client is told and the bridge stops.
	e.do(req{method: "DELETE", path: "/api/mcp/tokens/" + tok.Token.ID, cookie: cookie, csrf: csrf, origin: origin})
	cs, done, err = run(tok.Secret)
	if err == nil {
		cs.Close()
		t.Fatal("a revoked token connected")
	}
	select {
	case err := <-done:
		if err != mcpbridge.ErrUnauthorized {
			t.Fatalf("bridge after a revoked token: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not stop on a revoked token")
	}
}

// Behind a local proxy control listens on loopback: the panel host is accepted there, and
// any other Host is refused, by the host lock of every route (404) and by the MCP endpoint
// itself (403) should it ever be reached otherwise.
func TestMCPHostIsThePanelHost(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cookie, csrf := e.login()
	tok := createMCPToken(t, e, cookie, csrf, `{"name":"Host","scopes":["read"]}`)
	host := panelHost
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = host
		e.h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	post := func(h http.Handler, url string) int {
		body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
		q, _ := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
		q.Header.Set("Authorization", "Bearer "+tok.Secret)
		q.Header.Set("Content-Type", "application/json")
		q.Header.Set("Accept", "application/json, text/event-stream")
		if h != nil {
			q.Host = host
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, q)
			return rec.Code
		}
		res, err := http.DefaultClient.Do(q)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := post(nil, srv.URL+"/mcp"); code != http.StatusOK {
		t.Fatalf("panel host on a loopback listener: %d", code)
	}
	for _, other := range []string{"evil.example.org", "localhost", "127.0.0.1"} {
		host = other
		if code := post(nil, srv.URL+"/mcp"); code != http.StatusNotFound {
			t.Fatalf("Host %s through the panel: %d", other, code)
		}
		if code := post(e.s.mcpHandler(), "http://"+other+"/mcp"); code != http.StatusForbidden {
			t.Fatalf("Host %s at the MCP endpoint: %d", other, code)
		}
	}
}
