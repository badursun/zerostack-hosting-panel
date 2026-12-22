-- Holding pages (P13 §4): suspended and maintenance pages, their optional end, each site's
-- own page, and the logo objects kept with the database so a restore point carries them.
ALTER TABLE sites ADD COLUMN maintenance INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN maintenance_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN holding_page TEXT NOT NULL DEFAULT '';

CREATE TABLE holding_logos (
    sha256 TEXT    PRIMARY KEY,
    type   TEXT    NOT NULL,
    size   INTEGER NOT NULL,
    data   BLOB    NOT NULL
);
