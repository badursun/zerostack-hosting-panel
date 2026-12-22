-- Last configuration problem seen while checking Turnstile responses for a site, so the
-- panel can warn instead of forms failing silently. Cleared on a good answer or settings save.
CREATE TABLE form_turnstile_health (
    site_id    TEXT    PRIMARY KEY,
    problem    TEXT    NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
);
