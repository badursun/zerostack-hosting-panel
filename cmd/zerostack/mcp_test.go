package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPBridgeCommand(t *testing.T) {
	const tok = "zs_mcp_abc_secretpart123"
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":1,"result":{"echo":%q}}`, body)
	}))
	defer srv.Close()
	t.Setenv("ZEROSTACK_MCP_URL", "")
	t.Setenv("ZEROSTACK_MCP_TOKEN", "")
	call := func(stdin string, args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := mcpBridge(args, strings.NewReader(stdin), &out, &errOut)
		return code, out.String(), errOut.String()
	}
	file := filepath.Join(t.TempDir(), "token")
	os.WriteFile(file, []byte(tok+"\n"), 0o600)
	ping := `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"

	code, out, errOut := call(ping, "--url", srv.URL+"/mcp", "--token-file", file)
	if code != 0 || !strings.Contains(out, `"id":1`) || len(auth) != 1 || auth[0] != "Bearer "+tok {
		t.Fatalf("file token: %d %q %q %v", code, out, errOut, auth)
	}
	if strings.Contains(errOut, tok) || strings.Contains(out, "secretpart") && !strings.Contains(out, "echo") {
		t.Fatal("the token reached the output")
	}

	t.Setenv("ZEROSTACK_MCP_URL", srv.URL+"/mcp")
	t.Setenv("ZEROSTACK_MCP_TOKEN", tok)
	if code, _, errOut := call(ping); code != 0 || auth[len(auth)-1] != "Bearer "+tok {
		t.Fatalf("environment: %d %s", code, errOut)
	}

	// Refusals: a token on the command line, no token, plain http to another host.
	if code, _, _ := call(ping, "--token", tok); code != 2 {
		t.Fatalf("--token accepted: %d", code)
	}
	t.Setenv("ZEROSTACK_MCP_TOKEN", "")
	if code, _, errOut := call(ping); code != 1 || !strings.Contains(errOut, "no token") {
		t.Fatalf("no token: %d %s", code, errOut)
	}
	if code, _, errOut := call(ping, "--url", "http://panel.example.com/mcp", "--token-file", file); code != 1 || !strings.Contains(errOut, "https") {
		t.Fatalf("plain http: %d %s", code, errOut)
	}
	// A token file others can read is used, with a warning.
	open := filepath.Join(t.TempDir(), "open")
	os.WriteFile(open, []byte(tok), 0o644)
	if code, _, errOut := call(ping, "--token-file", open); code != 0 || !strings.Contains(errOut, "chmod 600") {
		t.Fatalf("readable token file: %d %s", code, errOut)
	}
}

func TestMCPBridgeVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := mcpBridge([]string{"--version"}, strings.NewReader(""), &out, &errOut); code != 0 || !strings.HasPrefix(out.String(), "zerostack mcp ") {
		t.Fatalf("version: %d %q %q", code, out.String(), errOut.String())
	}
}
