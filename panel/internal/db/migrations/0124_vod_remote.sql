-- Remote titles: a library whose movies and episodes are stream URLs
-- (migrated from an Xtream UI / XUI One panel, or added by hand) instead of
-- files on a storage server. Such a file has no root; its source_url is
-- where the player is sent (like a direct VOD stream).
ALTER TABLE vod_libraries ADD COLUMN source TEXT NOT NULL DEFAULT 'files' CHECK (source IN ('files', 'remote'));
ALTER TABLE vod_files ALTER COLUMN root_id DROP NOT NULL;
ALTER TABLE vod_files ADD COLUMN source_url TEXT NOT NULL DEFAULT '';
ALTER TABLE vod_files ADD CONSTRAINT vod_files_place CHECK ((root_id IS NOT NULL) <> (source_url <> ''));
-- one row per URL and title / episode (the (root_id, rel_path) key does not hold without a root)
CREATE UNIQUE INDEX vod_files_remote_idx ON vod_files (item_id, COALESCE(episode_id, 0), source_url) WHERE root_id IS NULL;
