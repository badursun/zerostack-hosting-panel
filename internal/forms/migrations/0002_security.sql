-- Daily random salts for address hashes; old days are deleted when the next day starts.
CREATE TABLE form_ip_salts (
    day        TEXT    PRIMARY KEY,
    salt       BLOB    NOT NULL,
    created_at INTEGER NOT NULL
);

-- The size of everything is asked for with every message; without this the texts would be read.
CREATE INDEX form_messages_size ON form_messages(state, size);
