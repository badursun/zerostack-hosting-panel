-- Health of all sites (P13 §3): the last stored answer for each site and the levels the daily
-- mail last compared against, so it warns only when a site got worse.
CREATE TABLE site_health (
    site_id    TEXT    PRIMARY KEY REFERENCES sites (id),
    status     TEXT    NOT NULL CHECK (status IN ('ok', 'yellow', 'red', 'grey')),
    reason     TEXT    NOT NULL DEFAULT '',
    checked_at INTEGER NOT NULL
);

CREATE TABLE site_health_baseline (
    site_id TEXT PRIMARY KEY,
    status  TEXT NOT NULL CHECK (status IN ('ok', 'yellow', 'red', 'grey'))
);
