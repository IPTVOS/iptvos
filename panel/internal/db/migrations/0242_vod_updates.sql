-- When an episode came into the library, and when a title last got something
-- to watch: a film as it was added, a series with its newest episode. The
-- apps' last_modified and "Recently added" go by it.
ALTER TABLE vod_episodes ADD COLUMN IF NOT EXISTS added_at TIMESTAMPTZ;
UPDATE vod_episodes e SET added_at = COALESCE((SELECT min(f.added_at) FROM vod_files f WHERE f.episode_id = e.id), i.added_at)
  FROM vod_items i WHERE i.id = e.item_id AND e.added_at IS NULL;
ALTER TABLE vod_episodes ALTER COLUMN added_at SET DEFAULT now();
ALTER TABLE vod_episodes ALTER COLUMN added_at SET NOT NULL;

ALTER TABLE vod_items ADD COLUMN IF NOT EXISTS content_at TIMESTAMPTZ;
UPDATE vod_items i SET content_at = GREATEST(i.added_at, (SELECT max(e.added_at) FROM vod_episodes e WHERE e.item_id = i.id))
 WHERE i.content_at IS NULL;
ALTER TABLE vod_items ALTER COLUMN content_at SET DEFAULT now();
ALTER TABLE vod_items ALTER COLUMN content_at SET NOT NULL;
CREATE INDEX IF NOT EXISTS vod_items_content_idx ON vod_items (library_id, content_at DESC);
