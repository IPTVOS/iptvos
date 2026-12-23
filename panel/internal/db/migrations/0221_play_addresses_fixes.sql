-- Fixes to the play addresses (#190) and proxy servers (#191) before their
-- release (they ran on development databases only):
--
-- Main keeps its single play address (the panel's web server answers for
-- it): 0217 gave it a list entry too.
DELETE FROM engine_play_addresses a USING engine_servers s WHERE s.id = a.server_id AND s.role = 'main';

-- K-252: proxies exist so viewers never learn a stream server's address.
-- Viewers go to it directly only when the operator allows it.
ALTER TABLE engine_servers ALTER COLUMN proxy_direct SET DEFAULT false;
UPDATE engine_servers SET proxy_direct = false;

-- A reseller's own domain is its own: one row for the name over every
-- server and scheme (DNS pointing at the server stays the proof).
DELETE FROM engine_play_addresses a USING engine_play_addresses b
 WHERE a.added_by = 'reseller' AND b.added_by = 'reseller' AND a.id > b.id
   AND lower(regexp_replace(a.url, '^https?://', '')) = lower(regexp_replace(b.url, '^https?://', ''));
CREATE UNIQUE INDEX engine_play_addresses_reseller_name ON engine_play_addresses (lower(regexp_replace(url, '^https?://', '')))
    WHERE added_by = 'reseller';

-- Resellers' adds and removals (a rate limit per account tree) and failed
-- certificates by name (the CA's limit on failed validations: a removed
-- and re-added domain waits as well).
CREATE TABLE engine_play_domain_log (
    account_id BIGINT NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX engine_play_domain_log_account ON engine_play_domain_log (account_id, at);

CREATE TABLE engine_addr_cert_failures (
    name      TEXT PRIMARY KEY,
    failed_at TIMESTAMPTZ NOT NULL,
    error     TEXT NOT NULL DEFAULT ''
);
