-- Source proxies: the operator's own proxies that the sources of a provider
-- go out through, as entries of their own, and groups of them with failover.
-- A proxy's password is stored encrypted (AES-GCM with SECRET_KEY), like a
-- provider's address. The last check is the panel's own, from the panel's
-- server; what each stream server sees of a proxy is not stored.
CREATE TABLE source_proxies (
    id              BIGSERIAL PRIMARY KEY,
    name            TEXT NOT NULL,
    kind            TEXT NOT NULL CHECK (kind IN ('http', 'https', 'socks5')),
    host            TEXT NOT NULL,
    port            INT  NOT NULL CHECK (port BETWEEN 1 AND 65535),
    username        TEXT NOT NULL DEFAULT '',
    password_enc    TEXT NOT NULL DEFAULT '',
    country         TEXT NOT NULL DEFAULT '',           -- the operator's note
    enabled         BOOLEAN NOT NULL DEFAULT true,
    max_connections INT  NOT NULL DEFAULT 0 CHECK (max_connections >= 0), -- 0 = no limit
    checked_at      TIMESTAMPTZ,
    check_ok        BOOLEAN,
    check_ms        INT  NOT NULL DEFAULT 0,
    check_error     TEXT NOT NULL DEFAULT '',
    exit_ip         TEXT NOT NULL DEFAULT '',
    exit_country    TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, host, port, username)
);

CREATE TABLE source_proxy_groups (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    mode       TEXT NOT NULL DEFAULT 'ordered' CHECK (mode IN ('ordered', 'shared')),
    -- when no proxy of the group works the sources are read directly: the
    -- provider then sees the server's own address
    direct     BOOLEAN NOT NULL DEFAULT false,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE source_proxy_group_members (
    group_id BIGINT NOT NULL REFERENCES source_proxy_groups (id) ON DELETE CASCADE,
    proxy_id BIGINT NOT NULL REFERENCES source_proxies (id) ON DELETE CASCADE,
    position INT NOT NULL,
    PRIMARY KEY (group_id, proxy_id)
);
CREATE INDEX source_proxy_group_members_proxy_idx ON source_proxy_group_members (proxy_id);

-- A provider uses no proxy, one proxy or a group. providers.proxy_enc (the
-- single HTTP proxy of before) stays until the panel's start has turned it
-- into an entry of source_proxies and set proxy_id: the password is sealed
-- with the panel's key, which SQL does not have. Until then, and when that
-- fails, the sources are read through proxy_enc exactly as before.
ALTER TABLE providers
    ADD COLUMN proxy_id       BIGINT REFERENCES source_proxies (id) ON DELETE SET NULL,
    ADD COLUMN proxy_group_id BIGINT REFERENCES source_proxy_groups (id) ON DELETE SET NULL,
    -- the guides its playlist names (SHA-256 of their addresses): they are
    -- fetched the provider's way too
    ADD COLUMN guide_hashes   TEXT[] NOT NULL DEFAULT '{}',
    ADD CONSTRAINT providers_one_proxy_choice CHECK (proxy_id IS NULL OR proxy_group_id IS NULL);
CREATE INDEX providers_proxy_idx ON providers (proxy_id) WHERE proxy_id IS NOT NULL;
CREATE INDEX providers_proxy_group_idx ON providers (proxy_group_id) WHERE proxy_group_id IS NOT NULL;
