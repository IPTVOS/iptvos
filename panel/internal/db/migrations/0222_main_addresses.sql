-- Main's own play addresses (owner, 19 Dec 2026: "Main Server de domainler
-- tanımlanacak … XUI'de basit ekleniyordu … tamamen sertifikasız çalışsın
-- mı yine de"): Main gets the same ordered list as the load balancers and
-- proxy servers (#190). Caddy on the panel's server serves every enabled
-- name over HTTP and, for a name whose certificate is on and whose DNS
-- points at the server, over HTTPS as well (its own ACME; deploy/panel/
-- iptvos, render_caddy). Main's rows are stored as http://name: HTTP is the
-- address that always works (old set-top boxes); the scheme a viewer gets
-- is chosen per player (#192).
--
-- tls: the address gets a certificate (default). Off: HTTP only, no ACME
-- attempt for it (every server).
-- panel: Main only: the admin and reseller panels answer on the name too;
-- a Main name without it serves viewers only (the player API, the portal,
-- streams, the customer area).
ALTER TABLE engine_play_addresses
    ADD COLUMN tls   BOOLEAN NOT NULL DEFAULT true,
    ADD COLUMN panel BOOLEAN NOT NULL DEFAULT false;

-- Main's play address set on its Settings tab (0221 removed it from the
-- list) is the list's first entry again, in the form of Main's rows:
-- http://name in lower case, no trailing slash; its check runs again
-- (pending). An address with a port is left out (Caddy answers Main's names
-- on ports 80 and 443 only).
INSERT INTO engine_play_addresses (server_id, position, url, state)
SELECT id, 1, 'http://' || regexp_replace(lower(rtrim(play_url, '/')), '^https?://', ''), 'pending' FROM engine_servers
 WHERE role = 'main' AND play_url ~* '^https?://([^/?#@:\[\]]+|\[[0-9a-f:.]+\])/?$'
ON CONFLICT DO NOTHING;
