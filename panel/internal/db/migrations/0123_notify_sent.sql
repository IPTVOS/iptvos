-- The notifier's dedupe (one message per key and window) survives a restart:
-- the "line expires soon" warning came again after every restart of the
-- panel (an update, a move) instead of once a day.
CREATE TABLE IF NOT EXISTS notify_sent (
    key     TEXT PRIMARY KEY,
    sent_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
