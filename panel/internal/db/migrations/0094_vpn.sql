-- VPN (phase 4): the branded player app tunnels its own traffic through
-- WireGuard servers. A tenant connects its OWN servers (installed over SSH
-- like load balancers; the iptv-vpn agent manages wg0) or uses servers of
-- the IPTV OS POOL (vendor-operated; the vendor hands the panel a controller
-- of its own on each assigned server). The panel is always the controller
-- of its devices' peers.
CREATE TABLE IF NOT EXISTS vpn_servers (
    id                    BIGSERIAL PRIMARY KEY,
    name                  TEXT NOT NULL,
    kind                  TEXT NOT NULL DEFAULT 'own' CHECK (kind IN ('own', 'pool')),
    region                TEXT NOT NULL DEFAULT '',         -- shown in the app (Settings › Apps › vpn_show_region)
    endpoint              TEXT NOT NULL DEFAULT '',         -- host:port the devices connect to (UDP)
    agent_url             TEXT NOT NULL DEFAULT '',         -- http://host:7443 (signed calls, X-Controller)
    server_public_key     TEXT NOT NULL DEFAULT '',         -- the server's WireGuard key (learnt from /v1/health)
    controller_id         TEXT NOT NULL DEFAULT '',         -- this panel's controller on the agent
    controller_secret_enc TEXT NOT NULL DEFAULT '',         -- sealed (secure.Box)
    admin_secret_enc      TEXT NOT NULL DEFAULT '',         -- own servers: the agent's admin controller (created at install)
    subnet                TEXT NOT NULL DEFAULT '',         -- the controller's tunnel subnet (10.77.n.0/24)
    max_peers             INT  NOT NULL DEFAULT 0,          -- 0 = the agent decides
    enabled               BOOLEAN NOT NULL DEFAULT true,
    last_seen_at          TIMESTAMPTZ,
    info                  JSONB NOT NULL DEFAULT '{}',      -- last /v1/health answer
    last_error            TEXT NOT NULL DEFAULT '',
    -- Own servers installed over SSH (reuse of the load-balancer provisioning).
    managed               BOOLEAN NOT NULL DEFAULT false,
    ssh_host              TEXT NOT NULL DEFAULT '',
    ssh_port              INT  NOT NULL DEFAULT 22,
    ssh_user              TEXT NOT NULL DEFAULT 'root',
    ssh_host_key          TEXT NOT NULL DEFAULT '',
    setup_status          TEXT NOT NULL DEFAULT '',         -- '' | running | done | failed
    setup_log             TEXT NOT NULL DEFAULT '',
    pool_ref              TEXT NOT NULL DEFAULT '',         -- pool servers: the vendor's server id
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS vpn_servers_pool_ref_idx ON vpn_servers (pool_ref) WHERE pool_ref <> '';

-- One peer per app device; a new key replaces the old peer.
CREATE TABLE IF NOT EXISTS vpn_peers (
    id             BIGSERIAL PRIMARY KEY,
    server_id      BIGINT NOT NULL REFERENCES vpn_servers (id) ON DELETE CASCADE,
    device_id      BIGINT NOT NULL UNIQUE REFERENCES app_devices (id) ON DELETE CASCADE,
    public_key     TEXT NOT NULL,
    address        TEXT NOT NULL DEFAULT '',                -- 10.77.n.x/32 allocated by the agent
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_handshake TIMESTAMPTZ,
    rx             BIGINT NOT NULL DEFAULT 0,
    tx             BIGINT NOT NULL DEFAULT 0,
    revoked_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS vpn_peers_server_idx ON vpn_peers (server_id);

-- The operator sells VPN per package; a line may override (package | on | off).
ALTER TABLE packages ADD COLUMN IF NOT EXISTS vpn_allowed BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE users ADD COLUMN IF NOT EXISTS vpn_allowed TEXT NOT NULL DEFAULT 'package' CHECK (vpn_allowed IN ('package', 'on', 'off'));
