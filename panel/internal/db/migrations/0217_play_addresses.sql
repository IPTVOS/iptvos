-- Several play addresses per stream server (#190): an ordered list of
-- domains and IP addresses viewers are sent to. Each has its own scope (for
-- everyone, for one reseller's lines, or for viewers from some countries),
-- its health (DNS points at the server, TLS valid, port reachable) and, for
-- a domain, its own certificate. The server's distribution over its general
-- addresses: the first healthy one in order (failover) or each in turn
-- (round robin). No rotation by itself (K-252): the list is the operator's.
--
-- Today's single play address becomes the first entry; engine_servers.play_url
-- stays the server's first address (relays, the port check and the IP
-- certificate use it), kept in step by the panel.

CREATE TABLE engine_play_addresses (
    id           SERIAL PRIMARY KEY,
    server_id    INT NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    position     INT NOT NULL DEFAULT 0,
    url          TEXT NOT NULL CHECK (url ~ '^https?://[^/?#@]+$' AND length(url) <= 300), -- scheme://host[:port]
    enabled      BOOLEAN NOT NULL DEFAULT true,
    -- the scope: a reseller's lines (its own domain or one the operator gave
    -- it), viewers from these countries (ISO codes), or everyone
    reseller_id  BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    countries    TEXT[] NOT NULL DEFAULT '{}',
    added_by     TEXT NOT NULL DEFAULT 'operator' CHECK (added_by IN ('operator', 'reseller')),
    -- health: pending (not checked yet), ok, failed (with the step and the error)
    state        TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'ok', 'failed')),
    failed_step  TEXT NOT NULL DEFAULT '' CHECK (failed_step IN ('', 'dns', 'port', 'tls', 'cert')),
    last_error   TEXT NOT NULL DEFAULT '',
    checked_at   TIMESTAMPTZ,
    failing_since TIMESTAMPTZ,
    -- a domain's own certificate (ACME through this server alone), the key
    -- sealed with SECRET_KEY
    cert_pem     TEXT NOT NULL DEFAULT '',
    cert_key_enc TEXT NOT NULL DEFAULT '',
    cert_dir     TEXT NOT NULL DEFAULT '',
    cert_error   TEXT NOT NULL DEFAULT '',
    cert_at      TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (reseller_id IS NULL OR cardinality(countries) = 0)
);

CREATE UNIQUE INDEX engine_play_addresses_url ON engine_play_addresses (server_id, lower(url));
CREATE INDEX engine_play_addresses_server ON engine_play_addresses (server_id, position);
CREATE INDEX engine_play_addresses_reseller ON engine_play_addresses (reseller_id) WHERE reseller_id IS NOT NULL;

ALTER TABLE engine_servers
    ADD COLUMN address_distribution TEXT NOT NULL DEFAULT 'failover' CHECK (address_distribution IN ('failover', 'round_robin'));

-- today's play address is the first entry (and counts as checked: it served
-- viewers until now)
INSERT INTO engine_play_addresses (server_id, position, url, state)
SELECT id, 1, rtrim(play_url, '/'), 'ok' FROM engine_servers WHERE play_url ~ '^https?://[^/?#@]+/?$';
