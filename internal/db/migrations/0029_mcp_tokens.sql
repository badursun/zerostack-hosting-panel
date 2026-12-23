-- Access tokens for the MCP endpoint (/mcp). Only a SHA-256 hash of the secret is stored; the
-- secret is shown once when the token is made. scopes is a comma list (read, content, publish,
-- lifecycle); sites a JSON array of site ids, empty for every site; expires_at NULL never ends.
CREATE TABLE mcp_tokens (
    id              TEXT    PRIMARY KEY,
    name            TEXT    NOT NULL UNIQUE,
    secret_hash     BLOB    NOT NULL,
    scopes          TEXT    NOT NULL,
    sites           TEXT    NOT NULL DEFAULT '[]',
    confirm_publish INTEGER NOT NULL DEFAULT 0,
    created_at      INTEGER NOT NULL,
    expires_at      INTEGER,
    last_used_at    INTEGER,
    last_used_ip    TEXT    NOT NULL DEFAULT ''
);
