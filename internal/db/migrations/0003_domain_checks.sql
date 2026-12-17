-- DNS state of each domain, next to the proxy route and TLS states.
ALTER TABLE site_domains ADD COLUMN dns_state TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE site_domains ADD COLUMN dns_detail TEXT NOT NULL DEFAULT '';
