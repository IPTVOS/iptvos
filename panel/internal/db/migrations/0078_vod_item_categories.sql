-- Manual categories for library series and movies ("Türk Dizileri", "Netflix"):
-- a series goes into a category of type 'series', a movie into one of type
-- 'vod'. One category per title; titles without one stay in their automatic
-- genre category. Rescans keep the item ids, so assignments survive them;
-- deleting the category (or the title) drops the assignment.
CREATE TABLE vod_item_categories (
    item_id     BIGINT PRIMARY KEY REFERENCES vod_items (id) ON DELETE CASCADE,
    category_id INT    NOT NULL REFERENCES categories (id) ON DELETE CASCADE
);
CREATE INDEX vod_item_categories_category_idx ON vod_item_categories (category_id);
