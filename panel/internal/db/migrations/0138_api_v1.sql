-- Reseller API v1 foundation (IPT-361).

-- Key scopes replace read_only: lines:read, lines:write, packages:read,
-- credits:read, account:read, account:admin. Old read-only keys keep reading
-- everything (every read scope); the others keep everything. read_only stays and is
-- written as "no write scope", so an older panel after a rollback still
-- refuses writes of keys that may not write.
ALTER TABLE api_keys ADD COLUMN scopes TEXT[] NOT NULL DEFAULT '{}';
-- Optional allow-list of IPs / CIDRs (empty = any address).
ALTER TABLE api_keys ADD COLUMN allowed_ips TEXT[] NOT NULL DEFAULT '{}';
UPDATE api_keys SET scopes = CASE WHEN read_only
    THEN ARRAY['lines:read', 'packages:read', 'credits:read', 'account:read']
    ELSE ARRAY['lines:read', 'lines:write', 'packages:read', 'credits:read', 'account:read', 'account:admin'] END;

-- The billing system's own id of a line (a WHMCS service id), so it can find
-- its line again. Unique per owning account.
ALTER TABLE users ADD COLUMN external_ref TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_external_ref ON users (COALESCE(owner_id, 0), external_ref) WHERE external_ref <> '';

-- Per-account API switch (the account above or the team turns it off; it
-- holds for every account below too).
ALTER TABLE admins ADD COLUMN api_allowed BOOLEAN NOT NULL DEFAULT true;

-- Idempotency-Key of API writes: the first response is kept 48 hours and
-- replayed for the same key and request. status 0 = still running.
CREATE TABLE api_idempotency (
    account_id   BIGINT NOT NULL,           -- 0 = the panel's ADMIN_TOKEN
    key          TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    status       INT NOT NULL DEFAULT 0,
    content_type TEXT NOT NULL DEFAULT '',
    body         BYTEA NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (account_id, key)
);
CREATE INDEX api_idempotency_created ON api_idempotency (created_at);
