-- Site-scoped Under Attack mode rules (Configuration Rules, phase http_config_settings) and
-- the saved values for the zone-wide bot protection toggled from the panel.

CREATE TABLE site_cloudflare_attack (
    site_id            TEXT    NOT NULL REFERENCES sites (id),
    zone_id            TEXT    NOT NULL,
    zone_name          TEXT    NOT NULL DEFAULT '',
    account_id         TEXT    NOT NULL,
    ruleset_id         TEXT    NOT NULL DEFAULT '',
    rule_id            TEXT    NOT NULL DEFAULT '',
    old_security_level TEXT    NOT NULL DEFAULT '', -- zone security_level before the rule, restored by removing the rule
    domains            TEXT    NOT NULL DEFAULT '[]', -- JSON list of the site's hosts the rule currently matches
    enabled_at         INTEGER NOT NULL,
    updated_at         INTEGER NOT NULL,
    PRIMARY KEY (site_id, zone_id)
);
CREATE INDEX site_cloudflare_attack_site ON site_cloudflare_attack (site_id);

-- One row per zone where ZeroStack enabled bot protection: snapshot holds only the fields
-- ZeroStack changed (old value + written value), so disabling restores only untouched fields.
CREATE TABLE cloudflare_bot_protection (
    zone_id     TEXT    PRIMARY KEY,
    zone_name   TEXT    NOT NULL DEFAULT '',
    account_id  TEXT    NOT NULL,
    plan        TEXT    NOT NULL,
    snapshot    TEXT    NOT NULL DEFAULT '[]', -- JSON [{field, old, new}]
    enabled_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
);
