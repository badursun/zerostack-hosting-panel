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
