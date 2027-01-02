-- One film or series in several languages: a work above the titles
-- (store/titleworks.go). No title is merged, moved or deleted: each one stays
-- a version of its work and keeps its id.

-- A run of "One title per film" (Tools), so it can be undone.
CREATE TABLE IF NOT EXISTS vod_work_batches (
    id         BIGSERIAL PRIMARY KEY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_by TEXT NOT NULL DEFAULT '',
    state      TEXT NOT NULL DEFAULT 'running' CHECK (state IN ('running', 'done', 'undoing', 'undone', 'failed')),
    titles     INT NOT NULL DEFAULT 0,
    works      INT NOT NULL DEFAULT 0,
    error      TEXT NOT NULL DEFAULT '',
    undone_at  TIMESTAMPTZ
);

-- tmdb_id NULL: a work made by hand (Same title as…) of titles TMDB does not
-- know. primary_item_id NULL: the oldest title of the work stands in.
CREATE TABLE IF NOT EXISTS vod_works (
    id              BIGSERIAL PRIMARY KEY,
    kind            TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    tmdb_id         INT,
    primary_item_id BIGINT REFERENCES vod_items (id) ON DELETE SET NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS vod_works_tmdb_idx ON vod_works (kind, tmdb_id) WHERE tmdb_id IS NOT NULL;
-- deleting a title asks which works it is the primary version of
CREATE INDEX IF NOT EXISTS vod_works_primary_idx ON vod_works (primary_item_id) WHERE primary_item_id IS NOT NULL;

-- work_hand: '' the grouping by TMDB id decides; 'joined' and 'separate' were
-- decided by hand and stay; 'undone' left with its batch (only a new run of
-- the tool groups it again). work_batch: the run that put the title there.
ALTER TABLE vod_items
    ADD COLUMN IF NOT EXISTS work_id    BIGINT REFERENCES vod_works (id) ON DELETE SET NULL,
    ADD COLUMN IF NOT EXISTS work_hand  TEXT NOT NULL DEFAULT '' CHECK (work_hand IN ('', 'joined', 'separate', 'undone')),
    ADD COLUMN IF NOT EXISTS work_batch BIGINT REFERENCES vod_work_batches (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS vod_items_work_idx ON vod_items (work_id) WHERE work_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS vod_items_work_batch_idx ON vod_items (work_batch) WHERE work_batch IS NOT NULL;

-- The languages of a file's audio and subtitle tracks (two letters, once
-- each, in track order), read from media. langs_at NULL: not read yet; the
-- panel fills them in the background in small batches, and again whenever
-- the file is probed anew.
ALTER TABLE vod_files
    ADD COLUMN IF NOT EXISTS audio_langs TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS sub_langs   TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN IF NOT EXISTS langs_at    TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS vod_files_langs_idx ON vod_files (id) WHERE langs_at IS NULL AND media IS NOT NULL;
CREATE OR REPLACE FUNCTION vod_files_media_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.media IS DISTINCT FROM OLD.media THEN
        NEW.langs_at := NULL;
        IF NEW.media IS NULL THEN
            NEW.audio_langs := '{}';
            NEW.sub_langs := '{}';
        END IF;
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS vod_files_media_changed ON vod_files;
CREATE TRIGGER vod_files_media_changed BEFORE UPDATE OF media ON vod_files FOR EACH ROW EXECUTE FUNCTION vod_files_media_changed();

-- The content language of a line and of a bouquet ('' = inherit: the line's,
-- then its bouquets', then the player's), and how a line's players list
-- titles ('' = the panel's setting, 'each' = every language, 'work' = one per
-- title).
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS vod_language TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS vod_listing  TEXT NOT NULL DEFAULT '' CHECK (vod_listing IN ('', 'each', 'work'));
ALTER TABLE bouquets ADD COLUMN IF NOT EXISTS vod_language TEXT NOT NULL DEFAULT '';
