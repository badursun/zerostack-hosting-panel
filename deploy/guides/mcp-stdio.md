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

- The `zerostack` program on the machine where the client runs. The release has it for Linux
  (`zerostack_linux_amd64`, `zerostack_linux_arm64`). Elsewhere, run the image with Docker (below).

## Connect

```sh
zerostack mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

Add the same command as a stdio server in the client, for example in Claude Code:

```sh
claude mcp add zerostack -- zerostack mcp --url https://panel.example.com/mcp --token-file ~/.config/zerostack/mcp-token
```

With Docker the token comes from the environment instead of a file:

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
