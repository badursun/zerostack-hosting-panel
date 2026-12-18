-- The last conversion of a site's images to WebP (ADR-0019).
CREATE TABLE site_image_runs (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    finished_at INTEGER NOT NULL,
    result      TEXT    NOT NULL
);
