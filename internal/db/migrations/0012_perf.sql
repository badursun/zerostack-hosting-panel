-- P8 performance: last analysis and optimization result per site and the latest local load
-- test state/report (one row per site; load tests run one at a time).
CREATE TABLE site_analysis (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    analyzed_at INTEGER NOT NULL,
    result      TEXT    NOT NULL
);

CREATE TABLE site_optimizations (
    site_id      TEXT    PRIMARY KEY REFERENCES sites (id),
    optimized_at INTEGER NOT NULL,
    result       TEXT    NOT NULL
);

CREATE TABLE site_loadtests (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    state       TEXT    NOT NULL CHECK (state IN ('queued', 'running', 'done', 'failed')),
    preset      TEXT    NOT NULL DEFAULT '',
    requests    INTEGER NOT NULL,
    concurrency INTEGER NOT NULL,
    max_seconds INTEGER NOT NULL,
    queued_at   INTEGER NOT NULL,
    started_at  INTEGER,
    finished_at INTEGER,
    result      TEXT    NOT NULL DEFAULT '',
    error       TEXT    NOT NULL DEFAULT ''
);
