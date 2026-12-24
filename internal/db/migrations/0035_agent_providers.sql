-- AI providers of the site agent (ADR-0028). The key itself is in `secrets`
-- (name agent.provider.<id>.key, encrypted under ZEROSTACK_SECRET_KEY, re-encrypted by
-- admin rotate-key); here only its masked hint. limits, prices and wires are the user's own
-- settings as JSON objects.
CREATE TABLE agent_providers (
    id              TEXT    PRIMARY KEY,
    kind            TEXT    NOT NULL CHECK (kind IN ('anthropic', 'openai', 'opencode')),
    name            TEXT    NOT NULL,
    key_hint        TEXT    NOT NULL,
    limits          TEXT    NOT NULL DEFAULT '{}',
    prices          TEXT    NOT NULL DEFAULT '{}',
    wires           TEXT    NOT NULL DEFAULT '{}',
    last_check_at   INTEGER NOT NULL DEFAULT 0,
    last_check_code TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL
);
