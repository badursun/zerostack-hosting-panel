-- Contact form messages live in control/forms.db, separate from the panel database (ADR-0021).
CREATE TABLE form_messages (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id TEXT NOT NULL,
    received_at INTEGER NOT NULL,
    state TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    page TEXT NOT NULL DEFAULT '',
    fields_enc BLOB NOT NULL,
    size INTEGER NOT NULL DEFAULT 0,
    ip_hash TEXT NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 0,
    next_at INTEGER NOT NULL DEFAULT 0,
    sent_at INTEGER,
    last_error TEXT NOT NULL DEFAULT '',
    text_hash TEXT NOT NULL DEFAULT ''
);
CREATE INDEX form_messages_site_state_received ON form_messages(site_id, state, received_at);
CREATE INDEX form_messages_site_received ON form_messages(site_id, received_at);
CREATE INDEX form_messages_ip_hash ON form_messages(ip_hash, received_at);
CREATE INDEX form_messages_text_hash ON form_messages(site_id, text_hash, received_at);
CREATE INDEX form_messages_due ON form_messages(state, next_at);
CREATE TABLE form_trap_counts (
    site_id TEXT NOT NULL,
    day TEXT NOT NULL,
    count INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, day)
);
CREATE TABLE form_mail_log (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    site_id TEXT NOT NULL,
    sent_at INTEGER NOT NULL,
    recipients INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX form_mail_log_sent_at ON form_mail_log(sent_at);
