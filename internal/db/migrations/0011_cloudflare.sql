-- Optional Cloudflare integration (ADR-0017): connected API tokens (the token itself lives in
-- the encrypted secrets table, cloudflare.token.<id>) and per-site cache purge settings.
CREATE TABLE cloudflare_accounts (
    id               TEXT    PRIMARY KEY CHECK (id LIKE 'cf_%'),
    label            TEXT    NOT NULL DEFAULT '',
    token_id         TEXT    NOT NULL UNIQUE, -- id from /user/tokens/verify
    token_expires_on INTEGER,                 -- Unix milliseconds, NULL when the token does not expire
    created_at       INTEGER NOT NULL
);

CREATE TABLE site_cloudflare (
    site_id           TEXT    PRIMARY KEY REFERENCES sites (id),
    auto_purge        INTEGER NOT NULL DEFAULT 0,
    -- Hostnames the site had at the last publication/purge, so a removed domain or a deleted
    -- site is still purged once even though it is no longer in site_domains.
    known_hosts       TEXT    NOT NULL DEFAULT '[]',
    -- Timestamp (ms) of the latest publication change; the purge job checks it to queue a
    -- follow-up when a change arrived while it was running, and the scheduler debounces it.
    purge_requested_at INTEGER NOT NULL DEFAULT 0,
    last_purge_at     INTEGER,
    last_purge_status TEXT    NOT NULL DEFAULT '' CHECK (last_purge_status IN ('', 'accepted', 'failed')),
    last_purge_error  TEXT    NOT NULL DEFAULT ''
);
