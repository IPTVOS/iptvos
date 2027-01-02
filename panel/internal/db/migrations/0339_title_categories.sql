-- A title in several manual categories, one of them the main one (0078 had
-- one per title). The main one is what an app that knows a single category
-- per title is told, and the one whose language the title's texts are
-- fetched in. Every category that was there stays, as the main one.
ALTER TABLE vod_item_categories ADD COLUMN IF NOT EXISTS main BOOLEAN NOT NULL DEFAULT false;
UPDATE vod_item_categories SET main = true;
ALTER TABLE vod_item_categories DROP CONSTRAINT IF EXISTS vod_item_categories_pkey;
ALTER TABLE vod_item_categories ADD PRIMARY KEY (item_id, category_id);
CREATE UNIQUE INDEX IF NOT EXISTS vod_item_categories_main_idx ON vod_item_categories (item_id) WHERE main;

-- A title with categories always has a main one: when rows come without one,
-- or the main one goes (taken out, or its category deleted), the first of the
-- rest in the panel's category order takes its place.
CREATE OR REPLACE FUNCTION vod_item_categories_keep_main() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- a deleted title fires this once per title, mostly with nothing to do
    IF NOT EXISTS (SELECT 1 FROM changed) THEN
        RETURN NULL;
    END IF;
    UPDATE vod_item_categories ic SET main = true
      FROM (SELECT DISTINCT ON (r.item_id) r.item_id, r.category_id
              FROM vod_item_categories r JOIN categories c ON c.id = r.category_id
             WHERE r.item_id IN (SELECT item_id FROM changed)
               AND NOT EXISTS (SELECT 1 FROM vod_item_categories m WHERE m.item_id = r.item_id AND m.main)
             ORDER BY r.item_id, c.sort_order, c.id) p
     WHERE ic.item_id = p.item_id AND ic.category_id = p.category_id;
    RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS vod_item_categories_main_ins ON vod_item_categories;
CREATE TRIGGER vod_item_categories_main_ins AFTER INSERT ON vod_item_categories
    REFERENCING NEW TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION vod_item_categories_keep_main();
DROP TRIGGER IF EXISTS vod_item_categories_main_del ON vod_item_categories;
CREATE TRIGGER vod_item_categories_main_del AFTER DELETE ON vod_item_categories
    REFERENCING OLD TABLE AS changed FOR EACH STATEMENT EXECUTE FUNCTION vod_item_categories_keep_main();
