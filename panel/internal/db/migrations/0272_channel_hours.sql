-- Viewer minutes per channel and hour for the last two days: the statistics'
-- range "24 h" (stat_channels counts whole days).
CREATE TABLE IF NOT EXISTS stat_channel_hours (
    hour           TIMESTAMPTZ NOT NULL,
    stream_id      BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    viewer_minutes INT    NOT NULL DEFAULT 0,
    peak           INT    NOT NULL DEFAULT 0,
    PRIMARY KEY (hour, stream_id)
);
CREATE INDEX IF NOT EXISTS stat_channel_hours_stream ON stat_channel_hours (stream_id);
