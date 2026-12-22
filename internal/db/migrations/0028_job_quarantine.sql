-- Crash quarantine for jobs that parse untrusted site content. Two unclean exits for the same
-- site and job kind isolate the job until new content is published or an administrator runs it.
CREATE TABLE job_quarantine (
    kind           TEXT    NOT NULL,
    site_id        TEXT    NOT NULL REFERENCES sites (id),
    crashes        INTEGER NOT NULL DEFAULT 0,
    generation     INTEGER NOT NULL DEFAULT 0,
    quarantined_at INTEGER,
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (kind, site_id)
);
