-- A library title's source knows how it is asked for and whether its
-- playlist still has it, like a stream's (0045, 0058): its own user agent,
-- referer and headers ('' / {} = the provider's user agent, nothing else),
-- when the provider's playlist stopped listing it, and since when its URL is
-- the one it has (NULL = since the file was added).
ALTER TABLE vod_files
    ADD COLUMN IF NOT EXISTS source_user_agent TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_referer    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS source_headers    JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS source_missing_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS source_at         TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS vod_files_missing_idx ON vod_files (item_id) WHERE source_missing_at IS NOT NULL;
