-- Two-factor sign-in (TOTP) for the administrator. The secret itself is in `secrets`
-- (name auth.totp, encrypted under ZEROSTACK_SECRET_KEY); here only whether it is on and the
-- last step used, so a code works once. Recovery codes are stored as SHA-256 hashes.
ALTER TABLE admin ADD COLUMN totp_enabled_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE admin ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

CREATE TABLE totp_recovery (
    code_hash  BLOB    PRIMARY KEY,
    created_at INTEGER NOT NULL,
    used_at    INTEGER
);
