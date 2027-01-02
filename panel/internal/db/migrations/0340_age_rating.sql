-- Age rating of a title: the age it is released from (NULL: not known) and
-- the rating it comes from as TMDB names it ("PG-13 (US)"; '' when typed by
-- hand). Both belong to the own field "age" (0314): typed by hand they stay.
ALTER TABLE vod_items
    ADD COLUMN IF NOT EXISTS age      SMALLINT CHECK (age BETWEEN 0 AND 21),
    ADD COLUMN IF NOT EXISTS age_text TEXT NOT NULL DEFAULT '';

-- A line's age lock: its players ask for the PIN before a title rated
-- age_pin or above (0: off, as every line before this column), with
-- age_unrated also before titles without a rating. age_leave_out: players
-- that cannot ask (playlists, apps with the line's login) do not list these
-- titles.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS age_pin       SMALLINT NOT NULL DEFAULT 0 CHECK (age_pin BETWEEN 0 AND 21),
    ADD COLUMN IF NOT EXISTS age_unrated   BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS age_leave_out BOOLEAN NOT NULL DEFAULT false;

-- A Watch Folder's categories for a new title, the first one its main one
-- (0339). category_id stays what it was: the first of them.
ALTER TABLE engine_watch_folders ADD COLUMN IF NOT EXISTS category_ids INT[] NOT NULL DEFAULT '{}';
UPDATE engine_watch_folders SET category_ids = ARRAY[category_id] WHERE category_id IS NOT NULL AND category_ids = '{}';
