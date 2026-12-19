-- Contact forms foundation (P12, ADR-0021): the site owner's address and expiry notice, plus
-- per-site form switch and settings. Settings are a JSON object, default empty.
ALTER TABLE sites ADD COLUMN owner_email TEXT NOT NULL DEFAULT '';
ALTER TABLE sites ADD COLUMN owner_notice INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN forms_enabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN forms_settings TEXT NOT NULL DEFAULT '{}';
