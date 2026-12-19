-- Indexes that give the panel list, deletion and report queries their order directly.
-- SQLite runs with temp_store=MEMORY; without them an ORDER BY over a large forms table
-- builds a temporary sort in memory.
CREATE INDEX form_messages_site_id ON form_messages (site_id, id);
CREATE INDEX form_messages_site_state_id ON form_messages (site_id, state, id);
CREATE INDEX form_messages_state_received ON form_messages (state, received_at, id);
