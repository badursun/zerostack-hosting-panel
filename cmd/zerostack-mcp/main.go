// Command zerostack-mcp is `zerostack mcp` alone: the stdio bridge to a ZeroStack panel's MCP
// endpoint, built for the machines MCP clients run on (macOS, Windows, Linux). It holds no
// server code.
package main

import (
	"os"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/mcpbridge"
)

func main() {
	os.Exit(mcpbridge.Main("zerostack-mcp", buildinfo.Version, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
