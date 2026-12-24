-- Agent sessions (ADR-0028): a conversation with the site agent about one site. It lives on the
-- server, not in a browser: turns run in the background, and a browser that comes back reads
-- the events it missed. messages is the transcript the model sees (raw keeps the provider's own
-- items, never sent to the browser); events are the live stream parts, numbered for SSE resume.
-- Uploads belong to the operation layer (internal/siteops).
CREATE TABLE agent_sessions (
    id          TEXT    PRIMARY KEY,
    site_id     TEXT    NOT NULL,
    provider_id TEXT    NOT NULL DEFAULT '',
    model       TEXT    NOT NULL DEFAULT '',
    title       TEXT    NOT NULL DEFAULT '',
    state       TEXT    NOT NULL DEFAULT 'idle', -- idle | running | stopping | interrupted | failed
    turn        INTEGER NOT NULL DEFAULT 0,
    draft_id    TEXT    NOT NULL DEFAULT '',
    usage       TEXT    NOT NULL DEFAULT '{}',
    error       TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
CREATE INDEX agent_sessions_updated ON agent_sessions (updated_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);

CREATE TABLE agent_messages (
    session_id TEXT    NOT NULL REFERENCES agent_sessions (id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    turn       INTEGER NOT NULL,
    role       TEXT    NOT NULL, -- user | assistant | tool
    parts      TEXT    NOT NULL,
    raw        BLOB,
    usage      TEXT    NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    PRIMARY KEY (session_id, seq)
);

CREATE TABLE agent_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    session_id TEXT    NOT NULL REFERENCES agent_sessions (id) ON DELETE CASCADE,
    turn       INTEGER NOT NULL,
    part       TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX agent_events_session ON agent_events (session_id, id);

