-- Code minification per site (ADR-0020): off by default, toggling is a release. The last run
-- result is shown beside the other performance tools.
ALTER TABLE sites ADD COLUMN minify_enabled INTEGER NOT NULL DEFAULT 0;
-- The files the person left out (JSON list of paths); later publications leave them out too.
ALTER TABLE sites ADD COLUMN minify_keep TEXT NOT NULL DEFAULT '[]';

CREATE TABLE site_minify_runs (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    finished_at INTEGER NOT NULL,
    result      TEXT    NOT NULL
);
