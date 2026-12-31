-- When an episode came into the library, and when a title last got something
-- to watch: a series with its newest episode. The apps' last_modified and
-- "Recently added" go by it. Both are NULL for what came with the title
-- (vod_items.added_at), so a large library is not rewritten: only later
-- episodes and their series get a date.
ALTER TABLE vod_episodes ADD COLUMN IF NOT EXISTS added_at TIMESTAMPTZ;
UPDATE vod_episodes e SET added_at = f.at
  FROM (SELECT episode_id, min(added_at) AS at FROM vod_files WHERE episode_id IS NOT NULL GROUP BY episode_id) f, vod_items i
 WHERE f.episode_id = e.id AND i.id = e.item_id AND e.added_at IS NULL AND f.at > i.added_at + interval '1 hour';
ALTER TABLE vod_episodes ALTER COLUMN added_at SET DEFAULT now();

ALTER TABLE vod_items ADD COLUMN IF NOT EXISTS content_at TIMESTAMPTZ;
UPDATE vod_items i SET content_at = e.at
  FROM (SELECT item_id, max(added_at) AS at FROM vod_episodes WHERE added_at IS NOT NULL GROUP BY item_id) e
 WHERE e.item_id = i.id AND i.content_at IS NULL;
