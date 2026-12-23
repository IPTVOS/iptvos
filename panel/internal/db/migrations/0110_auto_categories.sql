-- Automatic categories for library titles, real ones: a library groups its
-- titles by TMDB genre, by year range, or both, plus "smart" rows (recently
-- added, top rated, 4K …). They live in categories like any other – ordered,
-- renamed, put in bouquets, marked adult – with the rule that fills them
-- (auto_rule) and a key the sync finds them by (auto_key). Genres are kept by
-- TMDB id, the same in every language.
ALTER TABLE vod_items ADD COLUMN IF NOT EXISTS genre_ids INT[] NOT NULL DEFAULT '{}';

ALTER TABLE categories
    ADD COLUMN IF NOT EXISTS auto_key  TEXT,
    ADD COLUMN IF NOT EXISTS auto_rule JSONB;
CREATE UNIQUE INDEX IF NOT EXISTS categories_auto_key ON categories (auto_key) WHERE auto_key IS NOT NULL;

ALTER TABLE vod_libraries
    ADD COLUMN IF NOT EXISTS cat_mode   TEXT NOT NULL DEFAULT 'genre',               -- genre | years | genre_years | off
    ADD COLUMN IF NOT EXISTS cat_smart  TEXT[] NOT NULL DEFAULT '{recent,top_rated}', -- smart rows on top
    ADD COLUMN IF NOT EXISTS cat_years  JSONB NOT NULL DEFAULT '[]',                 -- [{from, to, label}]; [] = the default ranges
    ADD COLUMN IF NOT EXISTS cat_prefix BOOLEAN NOT NULL DEFAULT true;               -- names start with the library prefix ("EN | Action")
