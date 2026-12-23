-- Health of each channel: seen running, scheduled source checks and ingest
-- failures. status: ok | backup (main source down, a backup works) |
-- failing (recent failures) | dead (every source failed repeatedly).
CREATE TABLE stream_health (
    stream_id  BIGINT PRIMARY KEY REFERENCES streams(id) ON DELETE CASCADE,
    status     TEXT NOT NULL DEFAULT 'ok' CHECK (status IN ('ok', 'backup', 'failing', 'dead')),
    fails      INT  NOT NULL DEFAULT 0,      -- consecutive failed checks / ingests
    checked_at TIMESTAMPTZ,                  -- last scheduled source check
    ok_at      TIMESTAMPTZ,                  -- last time the channel worked
    fail_at    TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    auto_disabled BOOLEAN NOT NULL DEFAULT false -- switched off by the health check
);
