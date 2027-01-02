-- 24/7 channels of titles in several formats, with a sound language, whole
-- folders, series and categories, and a shuffle (store/playoutmix.go,
-- store/playoutsets.go).

-- format: '' = as before (a title with other codecs than the first one is
-- left out), else the channel's format, 'h264/aac': a title that differs
-- gets a prepared copy. audio_lang is used again: the column kept values
-- from before 2.0.4 that nothing read, so it starts empty (the first track,
-- as every channel played until now). audio_lang2: a second track of every
-- title. shuffle and seed: the order of each round. playing and playing_sig:
-- what plays, in which format and since when, as the panel last noted it
-- (store/playoutline.go; NULL: not yet): a changed list goes on from it.
-- edits counts what the team saved, so that two who edit the same channel do
-- not undo each other's work unseen.
UPDATE playout_channels SET audio_lang = '' WHERE audio_lang <> '';
ALTER TABLE playout_channels
    ADD COLUMN IF NOT EXISTS format      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS audio_lang2 TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS shuffle     BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS seed        BIGINT NOT NULL DEFAULT floor(random() * 9007199254740991)::bigint,
    ADD COLUMN IF NOT EXISTS playing     JSONB,
    ADD COLUMN IF NOT EXISTS playing_sig TEXT,
    ADD COLUMN IF NOT EXISTS edits       INT NOT NULL DEFAULT 0;

-- A set is a part of a channel's list that fills itself: the titles of a
-- Watch Folder (or of a directory in it), a whole series, a whole category.
-- Its titles are rows of playout_items (set_id) that the panel keeps in step;
-- position is where they begin in the list, also while the set is empty.
-- When the folder, the series or the category is deleted, the set goes and
-- the titles that are still there stay in the list as if picked by hand.
CREATE TABLE IF NOT EXISTS playout_sets (
    id           BIGSERIAL PRIMARY KEY,
    stream_id    BIGINT NOT NULL REFERENCES playout_channels (stream_id) ON DELETE CASCADE,
    position     INT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('folder', 'series', 'category')),
    watch_folder BIGINT REFERENCES engine_watch_folders (id) ON DELETE CASCADE,
    dir          TEXT NOT NULL DEFAULT '',        -- 'kids/': only what lies in this directory of the folder
    recursive    BOOLEAN NOT NULL DEFAULT true,   -- and in the directories below
    item_id      BIGINT REFERENCES vod_items (id) ON DELETE CASCADE,
    season       INT NOT NULL DEFAULT 0,          -- of a series: only this season (0: all)
    category_id  INT REFERENCES categories (id) ON DELETE CASCADE,
    sort         TEXT NOT NULL DEFAULT 'name' CHECK (sort IN ('name', 'random', 'newest')),
    at_time      TEXT NOT NULL DEFAULT '',
    days         SMALLINT NOT NULL DEFAULT 0,
    left_out     INT NOT NULL DEFAULT 0,          -- titles that did not fit into the list
    adult_out    INT NOT NULL DEFAULT 0,          -- adult titles, left out of a channel that is in no adult category
    CHECK (num_nonnulls(watch_folder, item_id, category_id) = 1)
);
CREATE INDEX IF NOT EXISTS playout_sets_stream ON playout_sets (stream_id);
ALTER TABLE playout_items ADD COLUMN IF NOT EXISTS set_id BIGINT REFERENCES playout_sets (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS playout_items_set ON playout_items (set_id) WHERE set_id IS NOT NULL;

-- The directory a Watch Folder's file lies in below the folder ('': in the
-- folder itself, or found before the servers said so).
ALTER TABLE engine_vod_files ADD COLUMN IF NOT EXISTS watch_dir TEXT NOT NULL DEFAULT '';

-- The prepared copies of library files the channels need: a title in
-- another format than its channel's plays as one. The server that holds the
-- file makes it once, in the background; key names what is in it, so
-- channels with the same format share it. A row goes when no channel needs
-- the copy any more, and the server deletes the copy when it needs the room.
-- Not a title, and not a file of the library. no_room: the copies have taken
-- up what the server gives them.
CREATE TABLE IF NOT EXISTS playout_copies (
    file_id     BIGINT NOT NULL REFERENCES engine_vod_files (id) ON DELETE CASCADE,
    key         TEXT NOT NULL,
    state       TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'building', 'ready', 'failed', 'no_room')),
    percent     INT NOT NULL DEFAULT 0,
    size        BIGINT NOT NULL DEFAULT 0,
    duration_ms BIGINT NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (file_id, key)
);

-- What a server gives the prepared copies of its disk, and what they take
-- there, as it says (0: it has not yet).
ALTER TABLE engine_servers
    ADD COLUMN IF NOT EXISTS copies_room BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS copies_used BIGINT NOT NULL DEFAULT 0;
