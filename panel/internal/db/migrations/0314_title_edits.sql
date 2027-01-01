-- Details edited by hand. A field the operator typed is named in own_fields:
-- a reload, a refresh and a fixed match leave it alone, and put what they
-- found for it into found (field -> value), so it can be given back.
ALTER TABLE vod_items
    ADD COLUMN IF NOT EXISTS country    TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS own_fields TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS found      JSONB NOT NULL DEFAULT '{}';
ALTER TABLE vod_episodes
    ADD COLUMN IF NOT EXISTS own_fields TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS found      JSONB NOT NULL DEFAULT '{}';

-- A season's own name, text and picture; a season without a row is
-- "Season <n>" with the series' poster.
CREATE TABLE IF NOT EXISTS vod_seasons (
    item_id  BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    season   INT NOT NULL,
    name     TEXT NOT NULL DEFAULT '',
    overview TEXT NOT NULL DEFAULT '',
    poster   TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (item_id, season)
);

-- Matching rules: a new title called like this is looked up under another
-- title, or is this TMDB title. title is what the operator typed (a file or
-- playlist name); title_key and year are what the import reads from it
-- (store.ruleKey; year 0: any).
CREATE TABLE IF NOT EXISTS vod_match_rules (
    id           SERIAL PRIMARY KEY,
    kind         TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    title        TEXT NOT NULL,
    title_key    TEXT NOT NULL,
    year         INT NOT NULL DEFAULT 0,
    search_title TEXT NOT NULL DEFAULT '',
    tmdb_id      INT NOT NULL DEFAULT 0,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, title_key, year)
);
