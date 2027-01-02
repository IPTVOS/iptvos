-- Subtitles a title gets after its import: uploaded by the operator or taken
-- from OpenSubtitles. They belong to the movie or the episode, not to one
-- file of it, so they stay when the file is replaced. One per title and
-- language, and one more with only what is foreign in the film (forced).
-- vtt_gz is clean WebVTT, gzip-compressed (size: its length as text); key
-- names it on the stream servers.
CREATE TABLE IF NOT EXISTS title_subtitles (
    id          BIGSERIAL PRIMARY KEY,
    item_id     BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    episode_id  BIGINT REFERENCES vod_episodes (id) ON DELETE CASCADE,
    lang        TEXT NOT NULL,                 -- the service's code: en, de, pt-br …
    source      TEXT NOT NULL CHECK (source IN ('upload', 'opensubtitles')),
    forced      BOOLEAN NOT NULL DEFAULT false,
    hearing     BOOLEAN NOT NULL DEFAULT false, -- for the hard of hearing
    machine     BOOLEAN NOT NULL DEFAULT false, -- translated by a machine
    name        TEXT NOT NULL DEFAULT '',      -- the file's name
    release     TEXT NOT NULL DEFAULT '',
    provider_id BIGINT NOT NULL DEFAULT 0,     -- the service's file id
    key         TEXT NOT NULL,
    vtt_gz      BYTEA NOT NULL,
    size        INT NOT NULL,
    auto        BOOLEAN NOT NULL DEFAULT false, -- taken by the panel itself
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE title_subtitles ALTER COLUMN vtt_gz SET STORAGE EXTERNAL; -- compressed already
CREATE UNIQUE INDEX IF NOT EXISTS title_subtitles_one ON title_subtitles (item_id, COALESCE(episode_id, 0), lang, forced);
CREATE INDEX IF NOT EXISTS title_subtitles_episode ON title_subtitles (episode_id) WHERE episode_id IS NOT NULL;

-- Subtitles the panel still looks for: asked by hand for a season (manual),
-- or by itself for new titles. A title without a hit is asked again later,
-- with growing gaps (tries, next_at); bad_files are the service's files that
-- turned out broken or never arrived and are not asked for again.
CREATE TABLE IF NOT EXISTS subtitle_wants (
    item_id    BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    episode_id BIGINT NOT NULL DEFAULT 0,       -- 0: the movie
    lang       TEXT NOT NULL,
    manual     BOOLEAN NOT NULL DEFAULT false,
    tries      INT NOT NULL DEFAULT 0,
    next_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error TEXT NOT NULL DEFAULT '',
    bad_files  BIGINT[] NOT NULL DEFAULT '{}',
    pending    BIGINT NOT NULL DEFAULT 0,       -- the file asked for whose text has not arrived (subtitle_links)
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, episode_id, lang)
);
CREATE INDEX IF NOT EXISTS subtitle_wants_next ON subtitle_wants (next_at);

-- Every download asked of the service. counted: the service answered with a
-- link and took it off the account's allowance; only those count against the
-- panel's daily budget. The others are requests that failed.
CREATE TABLE IF NOT EXISTS subtitle_downloads (
    id      BIGSERIAL PRIMARY KEY,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    auto    BOOLEAN NOT NULL DEFAULT false,
    counted BOOLEAN NOT NULL DEFAULT true
);
CREATE INDEX IF NOT EXISTS subtitle_downloads_at ON subtitle_downloads (at);

-- The link the service gave for a file whose text has not arrived yet. A
-- link is good for three hours and is read again instead of asking (and
-- paying) for the same file once more; while a row is here the panel does
-- not ask for the file by itself again. link_enc is sealed, hit what the
-- search said about the file.
CREATE TABLE IF NOT EXISTS subtitle_links (
    file_id  BIGINT PRIMARY KEY,
    link_enc TEXT NOT NULL,
    hit      JSONB NOT NULL DEFAULT '{}',
    asked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The set of added subtitles a file's home server has taken (its report);
-- the mirrors are told of that one.
ALTER TABLE engine_vod_files ADD COLUMN IF NOT EXISTS subs_rev TEXT NOT NULL DEFAULT '';
