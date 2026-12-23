-- The last failed push of an app-only server's allowed destinations is kept on the
-- server row so the VPN page shows it (a successful push clears it).
ALTER TABLE vpn_servers ADD COLUMN IF NOT EXISTS destinations_error TEXT NOT NULL DEFAULT '';
