-- A site has exactly one primary domain; the manifest reads it as a single value.
CREATE UNIQUE INDEX site_domains_one_primary ON site_domains (site_id) WHERE is_primary = 1;
