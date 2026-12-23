-- Notification channels: where the panel reports problems and events.
-- config is sealed with SECRET_KEY (bot tokens, webhook secrets).
CREATE TABLE notify_channels (
    id           SERIAL PRIMARY KEY,
    name         TEXT NOT NULL,
    kind         TEXT NOT NULL CHECK (kind IN ('telegram', 'email', 'webhook')),
    config_enc   TEXT NOT NULL,
    events       TEXT[] NOT NULL DEFAULT '{}',
    enabled      BOOLEAN NOT NULL DEFAULT true,
    last_error   TEXT NOT NULL DEFAULT '',
    last_sent_at TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
