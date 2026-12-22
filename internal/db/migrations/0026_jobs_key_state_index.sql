-- The worker's same-key check looks up running jobs by (kind, key, state).
CREATE INDEX jobs_key_state ON jobs (kind, key, state);
