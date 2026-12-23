-- Network rules of a line:
--   isp_lock  : only the provider (ASN) the line was first used from may use
--               it; isp_asn / isp_name are filled on first use (0 = not yet).
--   allow_vpn : exempt from the panel-wide VPN / proxy / data centre block.
ALTER TABLE users
    ADD COLUMN isp_lock  BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN isp_asn   BIGINT  NOT NULL DEFAULT 0,
    ADD COLUMN isp_name  TEXT    NOT NULL DEFAULT '',
    ADD COLUMN allow_vpn BOOLEAN NOT NULL DEFAULT false;
