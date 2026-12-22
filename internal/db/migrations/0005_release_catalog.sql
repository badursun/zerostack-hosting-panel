-- Release catalog (ADR-0009): what each publication contained, for the release list and
-- one-click rollback.
ALTER TABLE publications ADD COLUMN files INTEGER NOT NULL DEFAULT 0;
ALTER TABLE publications ADD COLUMN bytes INTEGER NOT NULL DEFAULT 0;
ALTER TABLE publications ADD COLUMN fingerprint TEXT NOT NULL DEFAULT '';
ALTER TABLE publications ADD COLUMN source TEXT NOT NULL DEFAULT '';
CREATE INDEX publications_site_generation ON publications (site_id, generation DESC);
