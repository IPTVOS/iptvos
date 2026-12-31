-- What is in a file on the stream servers (mediainfo.Info), as its server
-- reported it; NULL = not reported yet.
ALTER TABLE engine_vod_files ADD COLUMN IF NOT EXISTS media JSONB;

-- The library's row of such a file has its size (the totals count it).
UPDATE vod_files f SET size = v.size
  FROM engine_vod_files v
 WHERE f.item_id = v.item_id AND f.source_url = 'engine://' || v.id AND f.size <> v.size;
CREATE INDEX IF NOT EXISTS engine_vod_files_item ON engine_vod_files (item_id) WHERE item_id IS NOT NULL;
