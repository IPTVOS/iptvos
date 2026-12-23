-- First-party visitor statistics of the shop (internal/analytics), and the
-- features of the licence as the vendor's catalogue names them.
CREATE TABLE IF NOT EXISTS hits (
    id       BIGSERIAL PRIMARY KEY,
    at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    site     TEXT NOT NULL,
    visitor  TEXT NOT NULL,
    path     TEXT NOT NULL,
    event    TEXT NOT NULL DEFAULT 'view',
    ref      TEXT NOT NULL DEFAULT '',
    source   TEXT NOT NULL DEFAULT '',
    medium   TEXT NOT NULL DEFAULT '',
    campaign TEXT NOT NULL DEFAULT '',
    country  TEXT NOT NULL DEFAULT '',
    device   TEXT NOT NULL DEFAULT '',
    lang     TEXT NOT NULL DEFAULT '',
    item     TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS hits_site_at ON hits (site, at);
CREATE TABLE IF NOT EXISTS hit_salts (
    day  DATE PRIMARY KEY,
    salt BYTEA NOT NULL
);
ALTER TABLE license ADD COLUMN features TEXT[] NOT NULL DEFAULT '{}';
