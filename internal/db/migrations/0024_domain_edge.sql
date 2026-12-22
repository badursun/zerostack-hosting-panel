-- What a visitor's TLS connection reaches at Cloudflare's edge, and what certificate the
-- origin behind Cloudflare presents (Full strict needs a valid origin certificate).
ALTER TABLE site_domains ADD COLUMN tls_edge_state TEXT NOT NULL DEFAULT '';
ALTER TABLE site_domains ADD COLUMN tls_edge_error TEXT NOT NULL DEFAULT '';
ALTER TABLE site_domains ADD COLUMN tls_edge_deep INTEGER NOT NULL DEFAULT 0;
ALTER TABLE site_domains ADD COLUMN tls_edge_zone TEXT NOT NULL DEFAULT '';
ALTER TABLE site_domains ADD COLUMN tls_origin_state TEXT NOT NULL DEFAULT '';
