-- Subtitles a title gets after its import: uploaded by the operator or taken
-- from OpenSubtitles. They belong to the movie or the episode, not to one
-- file of it, so they stay when the file is replaced. One per title and
-- language. vtt is clean WebVTT; key names it on the stream servers.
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
    vtt         BYTEA NOT NULL,
    auto        BOOLEAN NOT NULL DEFAULT false, -- taken by the panel itself
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS title_subtitles_one ON title_subtitles (item_id, COALESCE(episode_id, 0), lang);

-- Subtitles the panel still looks for: asked by hand for a season (manual),
-- or by itself for new titles. A title without a hit is asked again later,
-- with growing gaps (tries, next_at); bad_files are the service's files that
-- turned out broken and are not taken again.
CREATE TABLE IF NOT EXISTS subtitle_wants (
    item_id    BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    episode_id BIGINT NOT NULL DEFAULT 0,       -- 0: the movie
    lang       TEXT NOT NULL,
    manual     BOOLEAN NOT NULL DEFAULT false,
    tries      INT NOT NULL DEFAULT 0,
    next_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_error TEXT NOT NULL DEFAULT '',
    bad_files  BIGINT[] NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, episode_id, lang)
);
CREATE INDEX IF NOT EXISTS subtitle_wants_next ON subtitle_wants (next_at);

-- Every download asked of the service, for the daily budget.
CREATE TABLE IF NOT EXISTS subtitle_downloads (
    id   BIGSERIAL PRIMARY KEY,
    at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    auto BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX IF NOT EXISTS subtitle_downloads_at ON subtitle_downloads (at);
