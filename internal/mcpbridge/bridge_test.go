package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const token = "zs_mcp_test_0123456789abcdef"

// sdkServer is a panel-like MCP endpoint built with the same SDK and options as control.
func sdkServer(t *testing.T, seen *[]http.Header) *httptest.Server {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "zerostack-test", Version: "test"}, nil)
	type in struct {
		Name string `json:"name"`
	}
	type out struct {
		Greeting string `json:"greeting"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "greet", Description: "says hello"}, func(_ context.Context, _ *mcp.CallToolRequest, a in) (*mcp.CallToolResult, out, error) {
		return nil, out{Greeting: "hello " + a.Name}, nil
	})
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		*seen = append(*seen, r.Header.Clone())
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.Header().Set("WWW-Authenticate", "Bearer")
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, `{"error":{"code":"mcp.unauthorized"}}`)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// connect runs the bridge between an SDK client (speaking stdio) and url.
func connect(t *testing.T, url, tok string) (*mcp.ClientSession, *bytes.Buffer, chan error) {
	t.Helper()
	toBridge, clientOut := io.Pipe()
	clientIn, fromBridge := io.Pipe()
	logs := &bytes.Buffer{}
	b := &Bridge{URL: url, Token: tok, Log: logs}
	done := make(chan error, 1)
	go func() {
		err := b.Run(context.Background(), toBridge, fromBridge)
		fromBridge.Close()
		done <- err
	}()
	client := mcp.NewClient(&mcp.Implementation{Name: "stdio-client", Version: "test"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cs, err := client.Connect(ctx, &mcp.IOTransport{Reader: clientIn, Writer: clientOut}, nil)
	if err != nil {
		t.Fatalf("connect through the bridge: %v (bridge log: %s)", err, logs)
	}
	return cs, logs, done
}

func TestBridgeWithTheSDK(t *testing.T) {
	var seen []http.Header
	srv := sdkServer(t, &seen)
	cs, logs, done := connect(t, srv.URL+"/mcp", token)
	ctx := context.Background()
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "greet" {
		t.Fatalf("tools: %+v %v", tools, err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "greet", Arguments: map[string]any{"name": "panel"}})
	if err != nil || res.IsError {
		t.Fatalf("call: %+v %v", res, err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), "hello panel") {
		t.Fatalf("result: %s", raw)
	}
	cs.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("bridge ended with %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the bridge did not end when the client closed")
	}
	// After initialize every request names the negotiated protocol version.
	versioned := 0
	for _, h := range seen {
		if h.Get("Authorization") != "Bearer "+token || h.Get("Origin") != "" {
			t.Fatalf("headers: %v", h)
		}
		if h.Get("MCP-Protocol-Version") != "" {
			versioned++
		}
	}
	if versioned < 2 {
		t.Fatalf("protocol version header on %d of %d requests", versioned, len(seen))
	}
	if strings.Contains(logs.String(), token) {
		t.Fatal("the token reached the log")
	}
}

func TestBridgeRefusedTokenStops(t *testing.T) {
	var seen []http.Header
	srv := sdkServer(t, &seen)
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}` + "\n")
	var out, logs bytes.Buffer
	err := (&Bridge{URL: srv.URL, Token: "zs_mcp_wrong", Log: &logs}).Run(context.Background(), in, &out)
	if err != ErrUnauthorized {
		t.Fatalf("run: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], `"id":1`) || !strings.Contains(lines[0], "refused the token") {
		t.Fatalf("answers: %q", out.String())
	}
	if len(seen) != 1 {
		t.Fatalf("requests after a refused token: %d", len(seen))
	}
	if strings.Contains(logs.String(), "zs_mcp_wrong") {
		t.Fatal("the token reached the log")
	}
}

// A fake server for what the SDK in stateless JSON mode does not do.
func TestBridgeStreamsSessionsAndRefusals(t *testing.T) {
	var mu sync.Mutex
	var sessions []string
	var deleted bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		sessions = append(sessions, r.Header.Get("Mcp-Session-Id"))
		mu.Unlock()
		if r.Method == http.MethodDelete {
			mu.Lock()
			deleted = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		switch m.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "sess-1")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":"2025-06-18","capabilities":{},"serverInfo":{"name":"s","version":"1"}}}`, m.ID)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "stream":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "id: 1\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\n")
			fmt.Fprintf(w, "data: \"params\":{\"progress\":1}}\n\n: comment\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{}}\n\n", m.ID)
		case "busy":
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
		case "moved":
			http.Redirect(w, r, "https://elsewhere.example/mcp", http.StatusTemporaryRedirect)
		case "slow":
			time.Sleep(300 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"slow":true}}`, m.ID)
		default:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{}}`, m.ID)
		}
	}))
	defer srv.Close()
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"slow"}`,
		`{"jsonrpc":"2.0","id":3,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":4,"method":"stream"}`,
		`{"jsonrpc":"2.0","id":5,"method":"busy"}`,
		`{"jsonrpc":"2.0","id":6,"method":"moved"}`,
		`not json`,
		``,
	}, "\n")
	var out bytes.Buffer
	if err := (&Bridge{URL: srv.URL, Token: token}).Run(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	var got []map[string]any
	sc := bufio.NewScanner(&out)
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("a line on stdout is not one JSON message: %q", sc.Text())
		}
		got = append(got, m)
	}
	byID := map[string]map[string]any{}
	var progress, parseErrors int
	for i, m := range got {
		if m["method"] == "notifications/progress" {
			progress++
			continue
		}
		id := fmt.Sprint(m["id"])
		if id == "<nil>" {
			parseErrors++
			continue
		}
		byID[id] = m
		if id == "2" && i == len(got)-1 && len(got) > 2 {
			// fine either way; order is checked below
		}
	}
	if progress != 1 || parseErrors != 1 {
		t.Fatalf("progress %d, parse errors %d: %v", progress, parseErrors, got)
	}
	for id, want := range map[string]string{"5": "try again in 7 seconds", "6": "does not follow it"} {
		e, _ := byID[id]["error"].(map[string]any)
		if e == nil || !strings.Contains(fmt.Sprint(e["message"]), want) {
			t.Fatalf("answer %s: %v", id, byID[id])
		}
	}
	for _, id := range []string{"1", "2", "3", "4"} {
		if byID[id]["result"] == nil {
			t.Fatalf("no result for %s: %v", id, got)
		}
	}
	// The slow call did not hold up the ping behind it.
	pos := map[string]int{}
	for i, m := range got {
		pos[fmt.Sprint(m["id"])] = i
	}
	if pos["3"] > pos["2"] {
		t.Fatalf("ping waited for the slow call: %v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	for i, s := range sessions[1:] {
		if s != "sess-1" {
			t.Fatalf("request %d without the session: %q", i+1, s)
		}
	}
	if !deleted {
		t.Fatal("the session was not closed at the end")
	}
}

func TestCheckURL(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://panel.example.com/mcp":         true,
		"http://localhost:8080/mcp":             true,
		"http://127.0.0.1/mcp":                  true,
		"http://[::1]:9/mcp":                    true,
		"http://panel.example.com/mcp":          false,
		"https://user:pw@panel.example.com/mcp": false,
		"https://panel.example.com/mcp?t=x":     false,
		"panel.example.com/mcp":                 false,
		"ftp://panel.example.com/mcp":           false,
	} {
		if _, err := CheckURL(raw); (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

func TestOversizedMessageIsRefusedAndTheNextOneGoesThrough(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":9,"result":{}}`)
	}))
	defer srv.Close()
	big := `{"jsonrpc":"2.0","id":8,"method":"x","params":"` + strings.Repeat("a", MaxMessage) + `"}`
	in := big + "\n" + `{"jsonrpc":"2.0","id":9,"method":"ping"}` + "\n"
	var out bytes.Buffer
	if err := (&Bridge{URL: srv.URL, Token: token}).Run(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !strings.Contains(out.String(), "larger than") || !strings.Contains(out.String(), `"id":9,"result"`) {
		t.Fatalf("calls %d, out %.300s", calls, out.String())
	}
}
