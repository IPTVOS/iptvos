-- The day of the daily channel report (notify/daily.go), so that a restart or
-- a mail server that does not answer loses nothing: one row per channel with
-- a problem since the last report, and when that was.
CREATE TABLE IF NOT EXISTS notify_daily_channels (
    link TEXT PRIMARY KEY,
    data JSONB NOT NULL
);
CREATE TABLE IF NOT EXISTS notify_daily (
    one   BOOLEAN PRIMARY KEY DEFAULT true CHECK (one),
    since TIMESTAMPTZ NOT NULL
);
