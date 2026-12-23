-- Order and channel numbers, as the apps show them:
--   * channels have a position inside each of their categories,
--   * a category can start its channel numbers at a fixed number (US from 100),
--   * a line can order its bouquets itself (NULL: the global bouquet order).
ALTER TABLE stream_categories ADD COLUMN position INT NOT NULL DEFAULT 0;
UPDATE stream_categories sc SET position = x.pos
  FROM (SELECT sc2.stream_id, sc2.category_id,
               row_number() OVER (PARTITION BY sc2.category_id ORDER BY s.sort_order, s.id) AS pos
          FROM stream_categories sc2 JOIN streams s ON s.id = sc2.stream_id) x
 WHERE x.stream_id = sc.stream_id AND x.category_id = sc.category_id;
CREATE INDEX stream_categories_position ON stream_categories (category_id, position);

ALTER TABLE categories ADD COLUMN number_start INT CHECK (number_start IS NULL OR number_start BETWEEN 1 AND 999999);

ALTER TABLE user_bouquets ADD COLUMN position INT;

-- bouquets without an order yet: by name
UPDATE bouquets b SET sort_order = x.pos
  FROM (SELECT id, row_number() OVER (ORDER BY sort_order, name) AS pos FROM bouquets) x
 WHERE x.id = b.id AND NOT EXISTS (SELECT 1 FROM bouquets WHERE sort_order <> 0);

-- New channels of a category go to its end (ties keep the old order: sort_order, id).
CREATE FUNCTION stream_category_position() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.position = 0 THEN
        SELECT COALESCE(max(position), 0) + 1 INTO NEW.position FROM stream_categories WHERE category_id = NEW.category_id;
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER stream_categories_position BEFORE INSERT ON stream_categories
    FOR EACH ROW EXECUTE FUNCTION stream_category_position();
