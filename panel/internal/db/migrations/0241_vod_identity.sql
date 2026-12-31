-- What a library source is called in its playlist ('' = not seen since this
-- column exists): with the stream's number it tells the same film or episode
-- under a new address from another one (Store.SyncProviderFiles).
ALTER TABLE vod_files ADD COLUMN IF NOT EXISTS source_name TEXT NOT NULL DEFAULT '';

-- A link edited by hand keeps the one its playlist has ('' = not edited): it
-- is left out of the playlist's changes, and can go back to that link.
ALTER TABLE vod_files
    ADD COLUMN IF NOT EXISTS playlist_url         TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS playlist_provider_id BIGINT REFERENCES providers (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS vod_files_playlist_provider_idx ON vod_files (playlist_provider_id) WHERE playlist_provider_id IS NOT NULL;

-- The language a title was imported in ('' = not known): the same series from
-- a German and an English group is two titles. A title placed in a category
-- with a language has that one.
ALTER TABLE vod_items ADD COLUMN IF NOT EXISTS language TEXT NOT NULL DEFAULT '';
UPDATE vod_items i SET language = c.content_language
  FROM vod_item_categories ic JOIN categories c ON c.id = ic.category_id
 WHERE ic.item_id = i.id AND i.language = '' AND c.content_language <> '';

-- A title's servers name stream servers that exist: a deleted one leaves the
-- lists, and a title left without any plays through the main server (0).
UPDATE vod_files f SET server_ids = x.ids
  FROM (SELECT v.id, COALESCE(array_agg(s ORDER BY o) FILTER (WHERE s = 0 OR EXISTS (SELECT 1 FROM engine_servers e WHERE e.id = s)), '{0}') AS ids
          FROM vod_files v, unnest(v.server_ids) WITH ORDINALITY AS u(s, o) GROUP BY v.id) x
 WHERE x.id = f.id AND f.server_ids <> x.ids;
CREATE OR REPLACE FUNCTION vod_files_server_gone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE vod_files SET server_ids = COALESCE(NULLIF(array_remove(server_ids, OLD.id), '{}'), '{0}') WHERE OLD.id = ANY(server_ids);
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS vod_files_server_gone ON engine_servers;
CREATE TRIGGER vod_files_server_gone AFTER DELETE ON engine_servers FOR EACH ROW EXECUTE FUNCTION vod_files_server_gone();
