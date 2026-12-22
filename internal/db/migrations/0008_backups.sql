-- Backup runs (shown in the panel) and the archives known to be in storage. Restore points
-- themselves are the manifests in storage, so they survive the loss of this database.
CREATE TABLE backup_runs (
    id             INTEGER PRIMARY KEY,
    trigger        TEXT    NOT NULL CHECK (trigger IN ('schedule', 'manual')),
    state          TEXT    NOT NULL CHECK (state IN ('running', 'done', 'failed', 'interrupted')),
    started_at     INTEGER NOT NULL,
    finished_at    INTEGER,
    snapshot       TEXT    NOT NULL DEFAULT '',
    sites          INTEGER NOT NULL DEFAULT 0,
    uploaded       INTEGER NOT NULL DEFAULT 0, -- site archives uploaded; the others were unchanged
    uploaded_bytes INTEGER NOT NULL DEFAULT 0,
    errors         TEXT    NOT NULL DEFAULT '[]' -- JSON: [{"site","name","error"}]
);

CREATE TABLE backup_archives (
    site_id     TEXT    NOT NULL,
    fingerprint TEXT    NOT NULL,
    sha256      TEXT    NOT NULL,
    size        INTEGER NOT NULL,
    PRIMARY KEY (site_id, fingerprint)
);
