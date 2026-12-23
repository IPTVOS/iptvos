-- VOD library: storage servers ("nodes", the load balancers), libraries
-- (e.g. Movies DE, Series EN), the folders each node holds for a library,
-- and the scanned files grouped into movies / series / episodes.

CREATE TABLE nodes (
    id           SERIAL PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    api_url      TEXT NOT NULL,             -- main -> node, e.g. http://10.0.0.11:8090 (private network)
    public_url   TEXT NOT NULL,             -- viewers -> node, e.g. https://lb1.example.com
    secret_enc   TEXT NOT NULL,             -- shared secret (sealed with SECRET_KEY)
    enabled      BOOLEAN NOT NULL DEFAULT true,
    last_seen_at TIMESTAMPTZ,
    info         JSONB NOT NULL DEFAULT '{}',  -- last /node/info: roots, disk space, load
    last_error   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE vod_libraries (
    id            SERIAL PRIMARY KEY,
    name          TEXT NOT NULL UNIQUE,     -- "Filme DE"
    kind          TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    language      TEXT NOT NULL DEFAULT 'de-DE',  -- TMDB metadata language
    prefix        TEXT NOT NULL DEFAULT '',  -- category prefix in apps, e.g. "DE"
    enabled       BOOLEAN NOT NULL DEFAULT true,
    sort_order    INT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A library folder on one node (node root id as reported by the agent).
CREATE TABLE vod_roots (
    id           SERIAL PRIMARY KEY,
    library_id   INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    node_id      INT NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    root         TEXT NOT NULL,
    last_scan_at TIMESTAMPTZ,
    scan_ms      INT NOT NULL DEFAULT 0,
    file_count   INT NOT NULL DEFAULT 0,
    total_bytes  BIGINT NOT NULL DEFAULT 0,
    scan_error   TEXT NOT NULL DEFAULT '',
    UNIQUE (node_id, root)
);

-- A movie or a series (one per library + top-level folder).
CREATE TABLE vod_items (
    id             BIGSERIAL PRIMARY KEY,
    library_id     INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    folder         TEXT NOT NULL,           -- "Inception (2010) {tmdb-27205}"
    title          TEXT NOT NULL,
    original_title TEXT NOT NULL DEFAULT '',
    year           INT,
    tmdb_id        INT,
    imdb_id        TEXT NOT NULL DEFAULT '',
    tvdb_id        INT,
    overview       TEXT NOT NULL DEFAULT '',
    poster         TEXT NOT NULL DEFAULT '',
    backdrop       TEXT NOT NULL DEFAULT '',
    genres         TEXT[] NOT NULL DEFAULT '{}',
    rating         REAL NOT NULL DEFAULT 0,
    runtime        INT NOT NULL DEFAULT 0,  -- minutes
    release_date   DATE,
    actors         TEXT NOT NULL DEFAULT '',
    director       TEXT NOT NULL DEFAULT '',
    trailer        TEXT NOT NULL DEFAULT '', -- YouTube key
    metadata_at    TIMESTAMPTZ,
    metadata_error TEXT NOT NULL DEFAULT '',
    added_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (library_id, folder)
);
CREATE INDEX vod_items_added_idx ON vod_items (library_id, added_at DESC);
CREATE INDEX vod_items_tmdb_idx ON vod_items (tmdb_id);
CREATE INDEX vod_items_pending_idx ON vod_items (id) WHERE metadata_at IS NULL;

CREATE TABLE vod_episodes (
    id       BIGSERIAL PRIMARY KEY,
    item_id  BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    season   INT NOT NULL,
    episode  INT NOT NULL,
    title    TEXT NOT NULL DEFAULT '',
    overview TEXT NOT NULL DEFAULT '',
    air_date DATE,
    still    TEXT NOT NULL DEFAULT '',
    runtime  INT NOT NULL DEFAULT 0,
    UNIQUE (item_id, season, episode)
);

CREATE TABLE vod_files (
    id            BIGSERIAL PRIMARY KEY,
    root_id       INT NOT NULL REFERENCES vod_roots (id) ON DELETE CASCADE,
    rel_path      TEXT NOT NULL,
    size          BIGINT NOT NULL,
    mtime         BIGINT NOT NULL,
    item_id       BIGINT REFERENCES vod_items (id) ON DELETE SET NULL,
    episode_id    BIGINT REFERENCES vod_episodes (id) ON DELETE SET NULL,
    resolution    INT NOT NULL DEFAULT 0,    -- 2160, 1080 …
    quality       TEXT NOT NULL DEFAULT '',  -- "Bluray-1080p"
    codec         TEXT NOT NULL DEFAULT '',
    hdr           BOOLEAN NOT NULL DEFAULT false,
    release_group TEXT NOT NULL DEFAULT '',
    container     TEXT NOT NULL DEFAULT '',  -- mkv, mp4 …
    added_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (root_id, rel_path)
);
CREATE INDEX vod_files_item_idx ON vod_files (item_id);
CREATE INDEX vod_files_episode_idx ON vod_files (episode_id);

-- Which bouquets include a library (none = visible to every line).
CREATE TABLE bouquet_libraries (
    bouquet_id INT NOT NULL REFERENCES bouquets (id) ON DELETE CASCADE,
    library_id INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    PRIMARY KEY (bouquet_id, library_id)
);
