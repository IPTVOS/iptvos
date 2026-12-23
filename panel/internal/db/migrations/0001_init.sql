-- Initial schema for the IPTVOS core.

CREATE TABLE categories (
    id            SERIAL PRIMARY KEY,
    name          TEXT NOT NULL,
    category_type TEXT NOT NULL DEFAULT 'live' CHECK (category_type IN ('live', 'vod', 'series')),
    sort_order    INT  NOT NULL DEFAULT 0,
    UNIQUE (name, category_type)
);

CREATE TABLE users (
    id                 BIGSERIAL PRIMARY KEY,
    username           TEXT NOT NULL UNIQUE CHECK (length(username) BETWEEN 1 AND 64),
    password           TEXT NOT NULL,                       -- bcrypt hash, never plaintext
    status             TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled', 'banned')),
    exp_date           TIMESTAMPTZ,                         -- NULL = never expires
    max_connections    INT  NOT NULL DEFAULT 1 CHECK (max_connections >= 0), -- 0 = unlimited
    active_connections INT  NOT NULL DEFAULT 0,             -- mirrored from Redis periodically
    lang_preference    TEXT NOT NULL DEFAULT 'en',
    is_trial           BOOLEAN NOT NULL DEFAULT false,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE streams (
    id             BIGSERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    stream_slug    TEXT NOT NULL UNIQUE CHECK (stream_slug ~ '^[a-zA-Z0-9_-]{1,64}$'),
    source_url     TEXT NOT NULL,
    stream_type    TEXT NOT NULL DEFAULT 'live' CHECK (stream_type IN ('live', 'vod')),
    on_demand      BOOLEAN NOT NULL DEFAULT true,
    category_id    INT REFERENCES categories (id) ON DELETE SET NULL,
    logo_url       TEXT NOT NULL DEFAULT '',
    epg_channel_id TEXT NOT NULL DEFAULT '',
    sort_order     INT  NOT NULL DEFAULT 0,
    enabled        BOOLEAN NOT NULL DEFAULT true,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX streams_type_idx ON streams (stream_type, sort_order) WHERE enabled;

-- Bouquets group streams into packages. A user with no bouquets sees every
-- enabled stream; a user with bouquets sees only the streams inside them.
CREATE TABLE bouquets (
    id         SERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE bouquet_streams (
    bouquet_id INT    NOT NULL REFERENCES bouquets (id) ON DELETE CASCADE,
    stream_id  BIGINT NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    PRIMARY KEY (bouquet_id, stream_id)
);
CREATE INDEX bouquet_streams_stream_idx ON bouquet_streams (stream_id);

CREATE TABLE user_bouquets (
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    bouquet_id INT    NOT NULL REFERENCES bouquets (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, bouquet_id)
);

CREATE TABLE settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO settings (key, value) VALUES
    ('server_name', 'IPTVOS'),
    ('default_lang', 'en');
