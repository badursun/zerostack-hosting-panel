-- Git source of a site (ADR-0011). Secrets (deploy key, webhook secret) live in the
-- encrypted secrets table, not here.
CREATE TABLE site_sources (
    site_id        TEXT    PRIMARY KEY REFERENCES sites (id),
    repo           TEXT    NOT NULL,
    branch         TEXT    NOT NULL,
    subdir         TEXT    NOT NULL DEFAULT '',
    auto_deploy    INTEGER NOT NULL DEFAULT 0,
    host_key       TEXT    NOT NULL DEFAULT '', -- SSH host key recorded on first use
    last_commit    TEXT    NOT NULL DEFAULT '',
    last_deploy_at INTEGER,
    last_error     TEXT    NOT NULL DEFAULT '',
    updated_at     INTEGER NOT NULL
);
