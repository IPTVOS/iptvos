-- When the guide a source uses now was imported: a failed import keeps the
-- guide before and says how old it is. NULL = not known (it failed when this
-- column came) or never imported.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS last_ok_at TIMESTAMPTZ;
UPDATE epg_sources SET last_ok_at = last_fetched_at WHERE last_ok_at IS NULL AND last_error = '' AND channel_count > 0;
-- The end of the last programme of the guide in use, in the source's own times
-- (without its offset); NULL = not known, there is none.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS guide_until TIMESTAMPTZ;
UPDATE epg_sources s SET guide_until = (SELECT max(stop) FROM epg_programmes WHERE source_id = s.id) WHERE guide_until IS NULL;
