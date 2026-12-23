-- Hot standby (BETA): the servers of the pair, the settings and what happened.
-- A server is identified by DATA_DIR/server-id (not replicated).
CREATE TABLE ha_peers (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    node_id      INT REFERENCES nodes (id) ON DELETE SET NULL, -- the load balancer it also is
    role         TEXT NOT NULL CHECK (role IN ('primary', 'standby', 'setup', 'replaced')),
    public_ip    TEXT NOT NULL DEFAULT '',
    ssh_host     TEXT NOT NULL DEFAULT '',
    ssh_port     INT NOT NULL DEFAULT 22,
    ssh_host_key TEXT NOT NULL DEFAULT '',
    version      TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE ha_config (
    id                BOOLEAN PRIMARY KEY DEFAULT true CHECK (id),
    auto              BOOLEAN NOT NULL DEFAULT false,  -- automatic takeover
    takeover_seconds  INT NOT NULL DEFAULT 180 CHECK (takeover_seconds BETWEEN 10 AND 3600), -- the core requires 180 s outside tests
    majority          BOOLEAN NOT NULL DEFAULT true,   -- the other load balancers must agree
    gen               BIGINT NOT NULL DEFAULT 1,       -- raised by every takeover
    repl_password_enc TEXT NOT NULL DEFAULT '',        -- replication login (sealed)
    lease_zone_id     TEXT NOT NULL DEFAULT '',        -- Cloudflare zone of the lease record
    lease_name        TEXT NOT NULL DEFAULT '',        -- _iptvos-ha.<zone>
    dns_pending       BOOLEAN NOT NULL DEFAULT false,  -- after a takeover: point the panel's records here
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO ha_config DEFAULT VALUES;

CREATE TABLE ha_events (
    id     BIGSERIAL PRIMARY KEY,
    at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    kind   TEXT NOT NULL,             -- setup | enabled | disabled | takeover | switchover | rebuilt | removed | fenced
    peer   TEXT NOT NULL DEFAULT '',
    detail TEXT NOT NULL DEFAULT ''
);
