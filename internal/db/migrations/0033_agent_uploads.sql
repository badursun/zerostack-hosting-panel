-- Files the administrator gives a site agent session (ADR-0028). The bytes are an object in
-- the site's content store (kept by the garbage collection while the row exists); they reach
-- the site only when the agent places one into the session's draft.
CREATE TABLE agent_uploads (
    id         TEXT    PRIMARY KEY,
    session_id TEXT    NOT NULL,
    site_id    TEXT    NOT NULL,
    name       TEXT    NOT NULL,
    size       INTEGER NOT NULL,
    sha256     TEXT    NOT NULL,
    media_type TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX agent_uploads_session ON agent_uploads (session_id);
CREATE INDEX agent_uploads_site ON agent_uploads (site_id);
