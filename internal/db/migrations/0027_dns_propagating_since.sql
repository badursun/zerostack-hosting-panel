-- First time the panel saw the current Cloudflare-correct record when Cloudflare did not
-- report modified_on; used to stop propagation from staying yellow forever.
ALTER TABLE site_domains ADD COLUMN dns_propagating_since INTEGER NOT NULL DEFAULT 0;
