-- Mail notifications (P6): renewal reminder events, per-recipient messages and delivery
-- attempts. Mail credentials live in the encrypted secrets table, never here.

CREATE TABLE notification_events (
    id                INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id           TEXT    REFERENCES sites (id), -- NULL only for a daily digest event
    period_expires_on TEXT    NOT NULL DEFAULT '',   -- site expiry this event belongs to (YYYY-MM-DD)
    threshold         TEXT    NOT NULL CHECK (threshold IN ('30', '7', '1', 'expired', 'digest')),
    key               TEXT    NOT NULL UNIQUE,       -- renewal:<site>:<expires>:<threshold> or digest:<date>
    state             TEXT    NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'skipped', 'digested')),
    payload           TEXT    NOT NULL DEFAULT '',   -- JSON list of sites (digest events only)
    created_at        INTEGER NOT NULL
);
CREATE INDEX notification_events_site ON notification_events (site_id, created_at);
CREATE INDEX notification_events_created ON notification_events (created_at);

CREATE TABLE mail_messages (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    event_id    INTEGER NOT NULL REFERENCES notification_events (id) ON DELETE CASCADE,
    recipient   TEXT    NOT NULL,
    subject     TEXT    NOT NULL,
    state       TEXT    NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'sending', 'sent', 'failed', 'uncertain')),
    last_error  TEXT    NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL,
    UNIQUE (event_id, recipient)
);
CREATE INDEX mail_messages_state ON mail_messages (state);

CREATE TABLE mail_attempts (
    id                     INTEGER PRIMARY KEY AUTOINCREMENT,
    message_id             INTEGER NOT NULL REFERENCES mail_messages (id) ON DELETE CASCADE,
    provider               TEXT    NOT NULL CHECK (provider IN ('smtp', 'resend')),
    attempt_no             INTEGER NOT NULL,
    started_at             INTEGER NOT NULL,
    finished_at            INTEGER,
    -- NULL while an attempt is in flight: seeing it after a restart means the outcome is unknown.
    outcome                TEXT    CHECK (outcome IS NULL OR outcome IN ('accepted', 'rejected', 'transient', 'timeout')),
    -- For rejected: the fault is on the provider side (auth/config/quota), so a fallback is allowed.
    provider_fault         INTEGER NOT NULL DEFAULT 0,
    provider_message_id    TEXT    NOT NULL DEFAULT '',
    error_sanitized        TEXT    NOT NULL DEFAULT '',
    fallback_of_attempt_id INTEGER REFERENCES mail_attempts (id) ON DELETE SET NULL,
    UNIQUE (message_id, attempt_no)
);
CREATE INDEX mail_attempts_message ON mail_attempts (message_id, attempt_no);
CREATE INDEX mail_attempts_started ON mail_attempts (started_at);
