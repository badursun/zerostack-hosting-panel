-- Certificate facts the checker observed, shown in the domain sheet.
ALTER TABLE site_domains ADD COLUMN tls_expires_at INTEGER;
ALTER TABLE site_domains ADD COLUMN tls_issuer TEXT NOT NULL DEFAULT '';

-- Connected Git accounts. The access token lives in the encrypted secrets table
-- (git.account.<id>), not here.
CREATE TABLE git_accounts (
    id         TEXT    PRIMARY KEY,
    provider   TEXT    NOT NULL CHECK (provider IN ('github', 'gitlab')),
    host       TEXT    NOT NULL,
    login      TEXT    NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (provider, host, login)
);

-- The account used to read a site's repository; NULL: public address or deploy key.
ALTER TABLE site_sources ADD COLUMN account_id TEXT REFERENCES git_accounts (id);
