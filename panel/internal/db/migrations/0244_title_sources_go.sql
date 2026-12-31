-- The URLs of a title that is deleted go with it (also with its library), but
-- for a file a Created channel plays. They used to stay behind without a
-- title, where nothing shows them; the ones left like that are removed.
CREATE OR REPLACE FUNCTION vod_items_sources_gone() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM vod_files f WHERE f.item_id = OLD.id AND f.root_id IS NULL
       AND NOT EXISTS (SELECT 1 FROM playout_items p WHERE p.file_id = f.id);
    RETURN OLD;
END $$;
DROP TRIGGER IF EXISTS vod_items_sources_gone ON vod_items;
CREATE TRIGGER vod_items_sources_gone BEFORE DELETE ON vod_items FOR EACH ROW EXECUTE FUNCTION vod_items_sources_gone();

DELETE FROM vod_files f WHERE f.item_id IS NULL AND f.root_id IS NULL AND f.source_url <> ''
   AND NOT EXISTS (SELECT 1 FROM playout_items p WHERE p.file_id = f.id);
