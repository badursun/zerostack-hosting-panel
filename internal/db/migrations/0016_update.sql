-- In-app updates: the last verified release description (release.json and its signature) or
-- the error code of the last check. Whether an update is offered is decided when it is read,
-- from the signed description and the running version, so the row is only a cache.
CREATE TABLE update_check (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    checked_at   INTEGER NOT NULL,
    release_json BLOB    NOT NULL DEFAULT x'',
    release_sig  BLOB    NOT NULL DEFAULT x'',
    error        TEXT    NOT NULL DEFAULT ''
);
