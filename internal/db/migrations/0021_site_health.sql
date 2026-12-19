-- Health of all sites (P13 §3): the levels the daily mail last compared against, so it warns
-- only when a site got worse. The current health is computed from the stored checks.
CREATE TABLE site_health_baseline (
    site_id TEXT PRIMARY KEY,
    status  TEXT NOT NULL CHECK (status IN ('ok', 'yellow', 'red', 'grey'))
);
