-- Code minification per site (ADR-0020): off by default, toggling is a release. The last run
-- result is shown beside the other performance tools.
ALTER TABLE sites ADD COLUMN minify_enabled INTEGER NOT NULL DEFAULT 0;

CREATE TABLE site_minify_runs (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    finished_at INTEGER NOT NULL,
    result      TEXT    NOT NULL
);
