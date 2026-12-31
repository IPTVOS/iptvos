-- Webhook events that wait for their delivery or their next attempt, so that
-- a restart of the panel loses none. A row goes once its event was delivered,
-- given up after the last attempt or too old (internal/webhooks).
CREATE TABLE webhook_outbox (
    id         BIGSERIAL   PRIMARY KEY,
    webhook_id BIGINT      NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
    event      TEXT        NOT NULL,
    event_id   TEXT        NOT NULL,           -- X-IPTVOS-Delivery, the same for every attempt
    body       TEXT        NOT NULL,           -- the JSON as it is sent
    tries      INT         NOT NULL DEFAULT 0, -- attempts that failed
    due_at     TIMESTAMPTZ,                    -- the next attempt (NULL: its turn)
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX webhook_outbox_hook ON webhook_outbox (webhook_id);
