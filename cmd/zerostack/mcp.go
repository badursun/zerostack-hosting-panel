package main

import (
	"io"

	"github.com/badursun/zerostack-hosting-panel/internal/buildinfo"
	"github.com/badursun/zerostack-hosting-panel/internal/mcpbridge"
)

// mcpBridge is `zerostack mcp`: the stdio side of the panel's MCP endpoint. The same command is
// built alone as zerostack-mcp for the machines MCP clients run on.
func mcpBridge(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return mcpbridge.Main("zerostack mcp", buildinfo.Version, args, stdin, stdout, stderr)
}
