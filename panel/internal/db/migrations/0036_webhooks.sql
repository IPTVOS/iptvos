-- Webhooks of the public API: events (line created, extended, expired …)
-- are POSTed as signed JSON to the URLs of the team or of resellers (theirs
-- only see their own lines).
CREATE TABLE webhooks (
    id          BIGSERIAL PRIMARY KEY,
    account_id  BIGINT REFERENCES admins(id) ON DELETE CASCADE,  -- NULL = created with the API token (team)
    url         TEXT NOT NULL,
    secret_enc  TEXT NOT NULL,             -- HMAC-SHA256 key, sealed
    events      TEXT[] NOT NULL DEFAULT '{}',  -- empty = every event
    enabled     BOOLEAN NOT NULL DEFAULT true,
    description TEXT NOT NULL DEFAULT '',
    last_status INT  NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    last_at     TIMESTAMPTZ,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE webhook_deliveries (
    id          BIGSERIAL PRIMARY KEY,
    webhook_id  BIGINT NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE,
    event       TEXT NOT NULL,
    event_id    TEXT NOT NULL,
    status      INT  NOT NULL,            -- HTTP status, 0 = no answer
    error       TEXT NOT NULL DEFAULT '',
    attempt     INT  NOT NULL,
    duration_ms INT  NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX webhook_deliveries_hook ON webhook_deliveries (webhook_id, id DESC);

-- Last scan for expired lines (event line.expired).
INSERT INTO settings (key, value) VALUES ('webhooks_expired_scan', '') ON CONFLICT DO NOTHING;
