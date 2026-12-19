-- Numbers for the start page: sums of requests and bytes for each site, never a visitor.
CREATE TABLE traffic_hours (
    hour     INTEGER NOT NULL, -- hours since 1970, UTC
    site_id  TEXT    NOT NULL,
    requests INTEGER NOT NULL,
    bytes    INTEGER NOT NULL,
    s2xx     INTEGER NOT NULL,
    s3xx     INTEGER NOT NULL,
    s4xx     INTEGER NOT NULL,
    s5xx     INTEGER NOT NULL,
    PRIMARY KEY (hour, site_id)
) WITHOUT ROWID;

CREATE TABLE traffic_days (
    day      TEXT    NOT NULL, -- YYYY-MM-DD in the business time zone
    site_id  TEXT    NOT NULL,
    requests INTEGER NOT NULL,
    bytes    INTEGER NOT NULL,
    s2xx     INTEGER NOT NULL,
    s3xx     INTEGER NOT NULL,
    s4xx     INTEGER NOT NULL,
    s5xx     INTEGER NOT NULL,
    PRIMARY KEY (day, site_id)
) WITHOUT ROWID;

-- What origin had counted when it was last asked. Written with the sums, so that nothing is added twice.
CREATE TABLE traffic_seen (
    site_id  TEXT    PRIMARY KEY,
    run      TEXT    NOT NULL,
    requests INTEGER NOT NULL,
    bytes    INTEGER NOT NULL,
    s2xx     INTEGER NOT NULL,
    s3xx     INTEGER NOT NULL,
    s4xx     INTEGER NOT NULL,
    s5xx     INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE server_load (
    at         INTEGER PRIMARY KEY,
    cpu        REAL    NOT NULL, -- percent of all processors; -1 where it cannot be read
    mem_used   INTEGER NOT NULL,
    mem_total  INTEGER NOT NULL, -- 0 where it cannot be read
    disk_used  INTEGER NOT NULL,
    disk_total INTEGER NOT NULL
);
