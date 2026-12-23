-- MCP calls that wait for the administrator: a token with confirm_publish does not change a site
-- by itself; the call is kept here with its arguments until it is confirmed or rejected in the
-- panel (or ends after seven days). state: waiting, done, failed, rejected, expired.
CREATE TABLE mcp_confirmations (
    id          TEXT    PRIMARY KEY,
    token_id    TEXT    NOT NULL,
    token_name  TEXT    NOT NULL,
    tool        TEXT    NOT NULL,
    site_id     TEXT    NOT NULL DEFAULT '',
    args        BLOB    NOT NULL,
    summary     TEXT    NOT NULL DEFAULT '{}',
    state       TEXT    NOT NULL DEFAULT 'waiting',
    created_at  INTEGER NOT NULL,
    decided_at  INTEGER,
    result      TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX mcp_confirmations_state ON mcp_confirmations (state, created_at);
