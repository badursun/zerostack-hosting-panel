-- Indexes so queries over growing tables keep their order without a temporary sort.
-- SQLite runs with temp_store=MEMORY in a memory-limited container; a sort over a large
-- table would otherwise hold every row in memory.

-- The latest finished mail for the dashboard connections and the messages of one event.
CREATE INDEX mail_messages_updated ON mail_messages (updated_at, id, state);
CREATE INDEX mail_messages_event_id ON mail_messages (event_id, id);

-- Requests of a busiest site across days, the oldest-first site list and a site's primary
-- domain lookup in the mail planner.
CREATE INDEX traffic_days_site_day ON traffic_days (site_id, day);
CREATE INDEX sites_created_id ON sites (created_at, id);
CREATE INDEX site_domains_site_primary ON site_domains (site_id, is_primary DESC, domain);
