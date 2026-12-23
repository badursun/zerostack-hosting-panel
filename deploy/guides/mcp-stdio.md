# MCP clients that only speak stdio

The panel's MCP endpoint is `https://<panel address>/mcp` (streamable HTTP). Most clients connect
to it directly with a token made in the panel. For a client that can only start a local program
and talk to it over stdin and stdout, `zerostack mcp` is a small bridge: it sends every message to
the endpoint as it is and writes the answers back. It has exactly the rights of the token; it
adds no tools and opens nothing on the server.

## What you need

- A token made in the panel, saved in a file only you can read:

  ```sh
  mkdir -p ~/.config/zerostack && chmod 700 ~/.config/zerostack
  printf '%s\n' '<the token>' > ~/.config/zerostack/mcp-token && chmod 600 ~/.config/zerostack/mcp-token
  ```

- The bridge on the machine where the client runs. Every release has `zerostack-mcp`, a small
  program that holds only the bridge: `zerostack-mcp_darwin_arm64` and `zerostack-mcp_darwin_amd64`
  (macOS), `zerostack-mcp_windows_amd64.exe` (Windows), `zerostack-mcp_linux_amd64` and
  `zerostack-mcp_linux_arm64` (Linux). `zerostack-mcp` and `zerostack mcp` (the server program) are
  the same command; the examples below use `zerostack-mcp`. Check the download against the
  release's `SHA256SUMS`, then make it executable and put it on your path:

  ```sh
  shasum -a 256 -c SHA256SUMS --ignore-missing
  chmod +x zerostack-mcp_darwin_arm64 && mv zerostack-mcp_darwin_arm64 /usr/local/bin/zerostack-mcp
  zerostack-mcp --version
  ```

  **macOS:** the program is not signed or notarized by Apple (that is outside this project), so
  Gatekeeper stops a downloaded copy. After checking the checksum, remove the download mark once:
  `xattr -d com.apple.quarantine /usr/local/bin/zerostack-mcp`. A file fetched with `curl` carries
  no such mark.

## Connect

```sh
zerostack-mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

Add the same command as a stdio server in the client, for example in Claude Code:

```sh
claude mcp add zerostack -- zerostack-mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

Without the program, Docker can run the bridge from the server image; the token then comes from
the environment instead of a file:

```sh
docker run -i --rm -e ZEROSTACK_MCP_TOKEN ghcr.io/badursun/zerostack:latest mcp --url https://panel.example.com/mcp
```

`ZEROSTACK_MCP_URL` can replace `--url`. The token is never accepted on the command line, where
other users of the machine could see it.

## What the bridge refuses

- Plain `http://` addresses, except `localhost`.
- Redirects: the token is only sent to the address given. Use the final address of the panel.
- Messages larger than 32 MB.

## Common errors

- *the panel refused the token (401)* — the token is wrong, expired or revoked. Make a new one in
  the panel; the bridge stops so the client shows the error.
- *the panel limits how often MCP is called* — wait the time it names and try again.
- *can be read by other users* — the token file is readable by others; `chmod 600` it.
