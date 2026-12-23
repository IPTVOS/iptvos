-- VOD on the 2.0 stream servers (#34): a file imported on a server (its home
-- node), its mirrors, and the title it plays. A file becomes a title (a
-- remote vod_files row with source_url 'engine://<id>') only once it is
-- ready, so players never see one that is not. A deleted file stays as 'deleted' (a
-- tombstone): the home node is told again whenever it still reports the file.
CREATE TABLE engine_vod_files (
    id            BIGSERIAL PRIMARY KEY,
    kind          TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    library_id    INT REFERENCES vod_libraries (id) ON DELETE SET NULL,
    source        TEXT NOT NULL DEFAULT '',   -- url | path | upload | watch
    source_ref    TEXT NOT NULL DEFAULT '',   -- the URL, the server path or the file name
    name          TEXT NOT NULL DEFAULT '',   -- the file name (title and episode are read from it)
    home_lb       INT REFERENCES engine_servers (id) ON DELETE SET NULL,
    mirrors       INT[] NOT NULL DEFAULT '{}',
    file_id       TEXT,                       -- the import's file id on the home node
    state         TEXT NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'importing', 'ready', 'failed', 'duplicate', 'deleting', 'deleted')),
    stage         TEXT NOT NULL DEFAULT '',   -- downloading, hash, probe, conform, derive …
    error         TEXT NOT NULL DEFAULT '',
    size          BIGINT NOT NULL DEFAULT 0,
    etag          TEXT NOT NULL DEFAULT '',
    duration      DOUBLE PRECISION NOT NULL DEFAULT 0,
    needs_variant BOOLEAN NOT NULL DEFAULT false,
    hls           BOOLEAN NOT NULL DEFAULT false,
    titled        BOOLEAN NOT NULL DEFAULT false, -- its title was made once (a title deleted later is not made again)
    item_id       BIGINT REFERENCES vod_items (id) ON DELETE SET NULL,
    episode_id    BIGINT REFERENCES vod_episodes (id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    ready_at      TIMESTAMPTZ
);
CREATE UNIQUE INDEX engine_vod_files_file ON engine_vod_files (home_lb, file_id) WHERE file_id IS NOT NULL;
