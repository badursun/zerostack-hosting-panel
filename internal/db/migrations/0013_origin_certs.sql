-- Cloudflare Origin CA certificate of a site (ADR-0017). The private key is in the encrypted
-- secrets table under key_ref; a renewal writes a new key_ref, so certificate and key always match.
CREATE TABLE site_origin_certs (
    site_id     TEXT    PRIMARY KEY REFERENCES sites (id),
    account_id  TEXT    NOT NULL,            -- cloudflare_accounts.id that issued it; may be gone
    cert_id     TEXT    NOT NULL,            -- Cloudflare's id, for revoking
    key_ref     TEXT    NOT NULL,
    chain       TEXT    NOT NULL,            -- PEM, public
    hosts       TEXT    NOT NULL,            -- JSON list
    not_after   INTEGER NOT NULL,            -- Unix milliseconds
    created_at  INTEGER NOT NULL,
    renew_error TEXT    NOT NULL DEFAULT ''  -- error code of the last failed renewal
);
