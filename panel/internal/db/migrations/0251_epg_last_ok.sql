-- When the guide a source uses now was imported: a failed import keeps the
-- guide before and says how old it is. NULL = not known (it failed when this
-- column came) or never imported.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS last_ok_at TIMESTAMPTZ;
UPDATE epg_sources SET last_ok_at = last_fetched_at WHERE last_ok_at IS NULL AND last_error = '' AND channel_count > 0;
