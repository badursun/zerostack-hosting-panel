-- Drafts of the site agent (ADR-0028): an unpublished set of a site's files, kept as its own
-- index beside the generations (content/sites/<site>/drafts/<id>.json) and sharing their
-- content-addressed objects. base_generation is the live generation the draft started from;
-- publishing refuses when live has moved on since. One draft per agent session.
CREATE TABLE drafts (
    id              TEXT    PRIMARY KEY,
    site_id         TEXT    NOT NULL,
    session_id      TEXT    NOT NULL DEFAULT '',
    base_generation INTEGER NOT NULL,
    state           TEXT    NOT NULL DEFAULT 'open', -- open | published | expired
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    published_generation INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX drafts_site ON drafts (site_id, state);
CREATE UNIQUE INDEX drafts_session ON drafts (session_id) WHERE session_id <> '' AND state = 'open';
