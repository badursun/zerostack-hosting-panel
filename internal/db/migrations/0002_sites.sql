-- Sites and their published state. The database is the desired state; the publication
-- manifest on disk is what origin serves.

CREATE TABLE sites (
    id                 TEXT    PRIMARY KEY,
    name               TEXT    NOT NULL,
    state              TEXT    NOT NULL CHECK (state IN ('active', 'suspended')),
    opens_on           TEXT    NOT NULL, -- YYYY-MM-DD in the business time zone
    expires_on         TEXT    NOT NULL,
    current_generation INTEGER NOT NULL DEFAULT 0,
    source_fingerprint TEXT    NOT NULL DEFAULT '',
    created_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    deleted_at         INTEGER
);

CREATE TABLE site_domains (
    domain      TEXT    PRIMARY KEY,
    site_id     TEXT    NOT NULL REFERENCES sites (id),
    is_primary  INTEGER NOT NULL DEFAULT 0,
    redirect    INTEGER NOT NULL DEFAULT 0, -- 1: answer with a 301 to the primary domain
    proxy_state TEXT    NOT NULL DEFAULT 'pending',
    tls_state   TEXT    NOT NULL DEFAULT 'unknown',
    checked_at  INTEGER,
    last_error  TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX site_domains_site ON site_domains (site_id);

CREATE TABLE site_redirects (
    id        INTEGER PRIMARY KEY,
    site_id   TEXT    NOT NULL REFERENCES sites (id),
    from_path TEXT    NOT NULL,
    to_target TEXT    NOT NULL,
    code      INTEGER NOT NULL CHECK (code IN (301, 308)),
    position  INTEGER NOT NULL,
    UNIQUE (site_id, from_path)
);

-- Operational journal for crash recovery; not a user-facing history.
CREATE TABLE publications (
    id         INTEGER PRIMARY KEY,
    site_id    TEXT    NOT NULL,
    generation INTEGER NOT NULL,
    reason     TEXT    NOT NULL,
    state      TEXT    NOT NULL CHECK (state IN ('staging', 'committed', 'failed')),
    created_at INTEGER NOT NULL,
    UNIQUE (site_id, generation)
);
