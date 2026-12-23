-- Logo library: index of github.com/tv-logo/tv-logos. Files are fetched on
-- first use (or all at once) and served from the panel at /logos/<path>.
CREATE TABLE logo_library (
    path    TEXT PRIMARY KEY,           -- countries/germany/zdf-de.png
    country TEXT NOT NULL,              -- folder: germany, misc/vod …
    code    TEXT NOT NULL DEFAULT '',   -- filename suffix: de, tr, us …
    key     TEXT NOT NULL,              -- normalized name for matching: "zdfinfo"
    name    TEXT NOT NULL,              -- "ZDF Info"
    size    INT  NOT NULL DEFAULT 0
);
CREATE INDEX logo_library_key_idx ON logo_library (key);
CREATE INDEX logo_library_country_idx ON logo_library (country);

-- EPG: XMLTV sources (free or paid, any number), their channels and programmes.
CREATE TABLE epg_sources (
    id              SERIAL PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,
    url             TEXT NOT NULL,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    priority        INT NOT NULL DEFAULT 100,   -- lower wins when several sources know a channel id
    refresh_hours   INT NOT NULL DEFAULT 12 CHECK (refresh_hours BETWEEN 1 AND 168),
    last_fetched_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    channel_count   INT NOT NULL DEFAULT 0,
    programme_count INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE epg_channels (
    source_id  INT  NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL,     -- XMLTV id, e.g. ZDF.de (= tvg-id)
    name       TEXT NOT NULL,     -- first display-name
    icon       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (source_id, channel_id)
);
CREATE INDEX epg_channels_id_idx ON epg_channels (channel_id);

CREATE TABLE epg_programmes (
    source_id   INT  NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    channel_id  TEXT NOT NULL,
    start       TIMESTAMPTZ NOT NULL,
    stop        TIMESTAMPTZ NOT NULL,
    title       TEXT NOT NULL,
    sub_title   TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (source_id, channel_id, start)
);
CREATE INDEX epg_programmes_channel_idx ON epg_programmes (channel_id, start);

-- Internal notes on a channel (never sent to players).
ALTER TABLE streams ADD COLUMN notes TEXT NOT NULL DEFAULT '';
