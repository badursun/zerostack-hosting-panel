package mcpbridge

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
)

const usage = `Usage:
  %[1]s --url https://panel.example.com/mcp --token-file FILE
  %[1]s --version

Connects an MCP client that only speaks stdio to the panel's MCP endpoint. It reads JSON-RPC
messages from stdin and writes the answers to stdout; it has the rights of the token, no more.
The token comes from --token-file or ZEROSTACK_MCP_TOKEN, never from the command line; the
address may also come from ZEROSTACK_MCP_URL. Notes go to stderr, without the token.
`

// Main is the command line of the bridge, shared by `zerostack mcp` and the small
// `zerostack-mcp` program built for the machines MCP clients run on. name is how it was called.
func Main(name, version string, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprintf(stderr, usage, name) }
	showVersion := fs.Bool("version", false, "print the version")
	rawURL := fs.String("url", os.Getenv("ZEROSTACK_MCP_URL"), "the panel's MCP endpoint")
	tokenFile := fs.String("token-file", "", "file holding the MCP token")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	if *showVersion {
		fmt.Fprintf(stdout, "%s %s\n", name, version)
		return 0
	}
	fail := func(err error) int {
		fmt.Fprintf(stderr, "%s: %v\n", name, err)
		return 1
	}
	u, err := CheckURL(*rawURL)
	if err != nil {
		return fail(err)
	}
	token, err := readToken(name, *tokenFile, stderr)
	if err != nil {
		return fail(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b := &Bridge{URL: u.String(), Token: token, Log: stderr, UserAgent: "zerostack-mcp/" + version}
	if err := b.Run(ctx, stdin, stdout); err != nil && !errors.Is(err, context.Canceled) {
		return fail(err)
	}
	return 0
}

// readToken takes the token from a file (first line) or ZEROSTACK_MCP_TOKEN.
func readToken(name, path string, stderr io.Writer) (string, error) {
	var raw string
	switch {
	case path != "":
		info, err := os.Stat(path)
		if err != nil {
			return "", fmt.Errorf("token file: %w", err)
		}
		if info.Mode().Perm()&0o077 != 0 {
			fmt.Fprintf(stderr, "%s: %s can be read by other users; keep it to yourself (chmod 600)\n", name, path)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("token file: %w", err)
		}
		raw, _, _ = strings.Cut(string(b), "\n")
	default:
		raw = os.Getenv("ZEROSTACK_MCP_TOKEN")
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("no token: give --token-file FILE or set ZEROSTACK_MCP_TOKEN (create a token in the panel)")
	}
	if strings.ContainsAny(raw, " \t\r\n") {
		return "", errors.New("the token must be a single word")
	}
	return raw, nil
}
