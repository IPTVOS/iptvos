-- Domains of the installation: where each one points (main server or a load
-- balancer) and what it is for. panel = admin and reseller panel (once one
-- is set, the panels answer only there), customer = customer area and web
-- player, shop = the shop ("/" opens it, no panels), login = the DNS
-- customers enter in their apps, delivery = stream traffic. Every enabled
-- domain gets its certificate on demand.
CREATE TABLE domains (
    id            BIGSERIAL PRIMARY KEY,
    host          TEXT        NOT NULL UNIQUE CHECK (host = lower(host) AND length(host) BETWEEN 3 AND 253),
    node_id       INT         REFERENCES nodes (id) ON DELETE CASCADE, -- NULL = main server
    roles         TEXT[]      NOT NULL DEFAULT '{}' CHECK (roles <@ ARRAY['panel', 'customer', 'shop', 'login', 'delivery']::TEXT[]),
    owner_id      BIGINT      REFERENCES admins (id) ON DELETE CASCADE, -- a reseller's own login DNS
    enabled       BOOLEAN     NOT NULL DEFAULT true,
    note          TEXT        NOT NULL DEFAULT '' CHECK (length(note) <= 300),
    status        TEXT        NOT NULL DEFAULT '',  -- ok | dns_missing | dns_mismatch | tls | unreachable
    status_detail TEXT        NOT NULL DEFAULT '',
    checked_at    TIMESTAMPTZ,
    cert_expires  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The shop domain setting becomes a domain with the shop role.
INSERT INTO domains (host, roles, note)
SELECT lower(value), '{shop}', 'shop' FROM settings WHERE key = 'shop_domain' AND value <> ''
ON CONFLICT DO NOTHING;
DELETE FROM settings WHERE key = 'shop_domain';
