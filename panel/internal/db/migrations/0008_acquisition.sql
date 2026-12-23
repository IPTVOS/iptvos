-- Acquisition (Radarr / Sonarr replacement): indexers, download clients on
-- the load balancers, quality profiles, the wanted list, downloads.
-- Requests and problem reports from resellers and lines.

CREATE TABLE indexers (
    id           SERIAL PRIMARY KEY,
    name         TEXT NOT NULL UNIQUE,
    url          TEXT NOT NULL,                  -- Newznab API base, e.g. https://indexer.example/api
    api_key_enc  TEXT NOT NULL,
    enabled      BOOLEAN NOT NULL DEFAULT true,
    priority     INT NOT NULL DEFAULT 50,        -- lower is searched first / wins ties
    movie_cats   TEXT NOT NULL DEFAULT '2000',
    tv_cats      TEXT NOT NULL DEFAULT '5000',
    last_ok_at   TIMESTAMPTZ,
    last_error   TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A SABnzbd-compatible client (nzbfast, SABnzbd, NZBGet) running on a node.
CREATE TABLE download_clients (
    id          SERIAL PRIMARY KEY,
    name        TEXT NOT NULL UNIQUE,
    url         TEXT NOT NULL,                   -- e.g. http://10.0.0.11:8080
    api_key_enc TEXT NOT NULL,
    category    TEXT NOT NULL DEFAULT 'iptvos',
    node_id     INT NOT NULL REFERENCES nodes (id) ON DELETE CASCADE,
    path_from   TEXT NOT NULL DEFAULT '',        -- client's completed path prefix …
    path_to     TEXT NOT NULL DEFAULT '',        -- … as seen by the node agent
    enabled     BOOLEAN NOT NULL DEFAULT true,
    last_ok_at  TIMESTAMPTZ,
    last_error  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE quality_profiles (
    id             SERIAL PRIMARY KEY,
    name           TEXT NOT NULL UNIQUE,
    min_resolution INT NOT NULL DEFAULT 720,
    max_resolution INT NOT NULL DEFAULT 1080,
    cutoff         INT NOT NULL DEFAULT 1080,    -- stop upgrading at this resolution
    require_words  TEXT[] NOT NULL DEFAULT '{}', -- release must contain one of them
    prefer_words   TEXT[] NOT NULL DEFAULT '{}',
    reject_words   TEXT[] NOT NULL DEFAULT '{}',
    min_size_mb    INT NOT NULL DEFAULT 0,
    max_size_gb    INT NOT NULL DEFAULT 0,       -- 0 = no limit (per movie / episode)
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO quality_profiles (name, min_resolution, max_resolution, cutoff, require_words, prefer_words, reject_words, max_size_gb) VALUES
 ('Deutsch 1080p', 720, 1080, 1080, '{german,deutsch,ger,dl,multi}', '{dl,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,dubbed.cam,md,ld}', 25),
 ('Deutsch 4K',    1080, 2160, 2160, '{german,deutsch,ger,dl,multi}', '{dl,hdr,dv,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,md,ld}', 80),
 ('English 1080p', 720, 1080, 1080, '{}', '{bluray,web-dl,webdl,amzn,nf}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,german,french,ita,spanish,turkish}', 25),
 ('English 4K',    1080, 2160, 2160, '{}', '{hdr,dv,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,german,french,ita,spanish,turkish}', 80);

-- A movie or series we want (and keep upgrading until the cutoff).
CREATE TABLE wanted (
    id             BIGSERIAL PRIMARY KEY,
    library_id     INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    kind           TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    tmdb_id        INT NOT NULL,
    imdb_id        TEXT NOT NULL DEFAULT '',
    tvdb_id        INT,
    title          TEXT NOT NULL,
    year           INT,
    poster         TEXT NOT NULL DEFAULT '',
    profile_id     INT NOT NULL REFERENCES quality_profiles (id),
    monitor        TEXT NOT NULL DEFAULT 'all' CHECK (monitor IN ('all', 'future', 'none')),
    status         TEXT NOT NULL DEFAULT 'wanted', -- wanted | downloading | available | upgrade | failed
    source         TEXT NOT NULL DEFAULT 'admin',  -- admin | request
    last_search_at TIMESTAMPTZ,
    last_error     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (library_id, tmdb_id)
);
CREATE INDEX wanted_search_idx ON wanted (status, last_search_at);

CREATE TABLE wanted_episodes (
    wanted_id BIGINT NOT NULL REFERENCES wanted (id) ON DELETE CASCADE,
    season    INT NOT NULL,
    episode   INT NOT NULL,
    title     TEXT NOT NULL DEFAULT '',
    air_date  DATE,
    status    TEXT NOT NULL DEFAULT 'missing',   -- missing | downloading | available | skipped
    PRIMARY KEY (wanted_id, season, episode)
);

CREATE TABLE downloads (
    id            BIGSERIAL PRIMARY KEY,
    wanted_id     BIGINT REFERENCES wanted (id) ON DELETE SET NULL,
    season        INT,
    episode       INT,
    client_id     INT REFERENCES download_clients (id) ON DELETE SET NULL,
    indexer_id    INT REFERENCES indexers (id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    guid          TEXT NOT NULL,
    size          BIGINT NOT NULL DEFAULT 0,
    resolution    INT NOT NULL DEFAULT 0,
    quality       TEXT NOT NULL DEFAULT '',
    score         INT NOT NULL DEFAULT 0,
    job_id        TEXT NOT NULL DEFAULT '',      -- nzo_id at the client
    status        TEXT NOT NULL DEFAULT 'queued', -- queued | downloading | importing | imported | failed
    progress      REAL NOT NULL DEFAULT 0,
    eta_seconds   INT NOT NULL DEFAULT 0,
    error         TEXT NOT NULL DEFAULT '',
    imported_path TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX downloads_active_idx ON downloads (status) WHERE status IN ('queued', 'downloading', 'importing');

CREATE TABLE release_blocklist (
    wanted_id  BIGINT NOT NULL REFERENCES wanted (id) ON DELETE CASCADE,
    guid       TEXT NOT NULL,
    title      TEXT NOT NULL,
    reason     TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (wanted_id, guid)
);

-- Requests: "please add this movie / series" (resellers, sub-resellers, lines).
CREATE TABLE requests (
    id             BIGSERIAL PRIMARY KEY,
    requester_kind TEXT NOT NULL CHECK (requester_kind IN ('account', 'line')),
    requester_id   BIGINT NOT NULL,
    requester_name TEXT NOT NULL,
    kind           TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    tmdb_id        INT NOT NULL,
    title          TEXT NOT NULL,
    year           INT,
    poster         TEXT NOT NULL DEFAULT '',
    language       TEXT NOT NULL DEFAULT 'de',    -- de | en … (picks the library)
    note           TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending', -- pending | approved | declined | available
    wanted_id      BIGINT REFERENCES wanted (id) ON DELETE SET NULL,
    reply          TEXT NOT NULL DEFAULT '',
    decided_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at     TIMESTAMPTZ
);
CREATE INDEX requests_status_idx ON requests (status, created_at DESC);
CREATE INDEX requests_tmdb_idx ON requests (kind, tmdb_id);

-- Problem reports: "channel does not play", "wrong audio" …
CREATE TABLE reports (
    id             BIGSERIAL PRIMARY KEY,
    reporter_kind  TEXT NOT NULL CHECK (reporter_kind IN ('account', 'line')),
    reporter_id    BIGINT NOT NULL,
    reporter_name  TEXT NOT NULL,
    target_kind    TEXT NOT NULL CHECK (target_kind IN ('channel', 'movie', 'series', 'episode', 'other')),
    target_id      BIGINT,
    target_name    TEXT NOT NULL DEFAULT '',
    reason         TEXT NOT NULL,                 -- no_playback | buffering | wrong_audio | bad_quality | wrong_epg | wrong_content | other
    message        TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'open',   -- open | in_progress | resolved | rejected
    reply          TEXT NOT NULL DEFAULT '',
    handled_by     TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX reports_status_idx ON reports (status, created_at DESC);

INSERT INTO settings (key, value) VALUES
    ('requests_enabled', 'true'),
    ('requests_auto_approve', 'false'),
    ('requests_per_day', '10'),
    ('acq_search_hours', '12'),
    ('acq_searches_per_cycle', '25')
ON CONFLICT (key) DO NOTHING;

-- Default quality profile per library (used for approved requests).
ALTER TABLE vod_libraries ADD COLUMN profile_id INT REFERENCES quality_profiles (id) ON DELETE SET NULL;
UPDATE vod_libraries SET profile_id = (SELECT id FROM quality_profiles WHERE name = 'Deutsch 1080p') WHERE language LIKE 'de%';
UPDATE vod_libraries SET profile_id = (SELECT id FROM quality_profiles WHERE name = 'English 1080p') WHERE language NOT LIKE 'de%';
