-- VPN phase 4b: several servers per tenant with a location (the app picks the
-- nearest), app-only tunnels (the agent only forwards to the panel and the
-- streaming servers – the allowed destinations are pushed by the panel) and
-- the bandwidth used per server.
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS country            TEXT NOT NULL DEFAULT '';   -- ISO 3166-1 alpha-2
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS city               TEXT NOT NULL DEFAULT '';
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS lat                DOUBLE PRECISION;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS lon                DOUBLE PRECISION;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS app_only           BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS destinations_at    TIMESTAMPTZ;                -- last push of the allowed destinations
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS destinations_count INT NOT NULL DEFAULT 0;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS destinations_hash  TEXT NOT NULL DEFAULT '';   -- of the pushed set (push only on change)
-- Usage of this panel's controller on the server (GET /v1/stats of the agent, every 5 min).
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS rx_total           BIGINT NOT NULL DEFAULT 0;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS tx_total           BIGINT NOT NULL DEFAULT 0;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS rx_month           BIGINT NOT NULL DEFAULT 0;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS tx_month           BIGINT NOT NULL DEFAULT 0;
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS usage_month        TEXT NOT NULL DEFAULT '';   -- YYYY-MM of rx_month / tx_month
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS stats_at           TIMESTAMPTZ;
