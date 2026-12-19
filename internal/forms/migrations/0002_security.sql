-- Daily random salts for address hashes; old days are deleted when the next day starts.
CREATE TABLE form_ip_salts (
    day        TEXT    PRIMARY KEY,
    salt       BLOB    NOT NULL,
    created_at INTEGER NOT NULL
);
