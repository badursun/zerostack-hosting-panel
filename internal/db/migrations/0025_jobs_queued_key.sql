-- A keyed job may have one running copy and at most one queued follow-up. Uniqueness applies
-- only while queued; the worker refuses to run a queued copy while the same key is running.
DROP INDEX jobs_active_key;
CREATE UNIQUE INDEX jobs_active_key ON jobs (kind, key) WHERE key IS NOT NULL AND state = 'queued';
