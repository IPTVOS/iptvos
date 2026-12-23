-- Upstream providers: M3U lines we take streams from. The playlist URL and an
-- optional outgoing proxy contain credentials and are stored encrypted
-- (AES-GCM with SECRET_KEY). Streams remember which provider feeds them, so
-- the provider's connection limit can be enforced on ingest and on checks.

CREATE TABLE providers (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,
    url_enc         TEXT NOT NULL,
    host            TEXT NOT NULL DEFAULT '',          -- shown in the panel (no credentials)
    max_connections INT  NOT NULL DEFAULT 1 CHECK (max_connections >= 0), -- 0 = unlimited
    enforce_limit   BOOLEAN NOT NULL DEFAULT true,     -- refuse ingests above the limit
    user_agent      TEXT NOT NULL DEFAULT '',
    proxy_enc       TEXT NOT NULL DEFAULT '',          -- http://user:pass@host:port
    enabled         BOOLEAN NOT NULL DEFAULT true,
    notes           TEXT NOT NULL DEFAULT '',
    entry_count     INT  NOT NULL DEFAULT 0,
    last_fetched_at TIMESTAMPTZ,
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE streams ADD COLUMN provider_id BIGINT REFERENCES providers (id) ON DELETE SET NULL;
CREATE INDEX streams_provider_idx ON streams (provider_id) WHERE provider_id IS NOT NULL;

-- Panel / playlist security defaults (see internal/settings).
INSERT INTO settings (key, value) VALUES
    ('playlist_enabled', 'true'),
    ('token_ttl_hours', '24'),
    ('bind_token_ip', 'false'),
    ('ua_blocklist', ''),
    ('ip_blocklist', ''),
    ('bruteforce_max', '10'),
    ('bruteforce_ban_minutes', '60'),
    ('api_per_minute', '300'),
    ('playlist_per_hour', '30')
ON CONFLICT (key) DO NOTHING;
