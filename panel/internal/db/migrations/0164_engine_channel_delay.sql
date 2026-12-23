-- Minute Delay of the 2.0 engine (#31): live plays this many minutes behind,
-- from the recording on the channel's timeshift server. It needs catch-up
-- (streams.archive_days) and must be shorter than it; a channel whose
-- catch-up is off plays live. delay_fallback: what viewers get when the
-- recording cannot serve the delay (live, or stop: no picture).
CREATE TABLE engine_channel_delay (
    stream_id      BIGINT PRIMARY KEY REFERENCES streams(id) ON DELETE CASCADE,
    minute_delay   INT NOT NULL DEFAULT 0 CHECK (minute_delay >= 0 AND minute_delay < 30 * 1440),
    delay_fallback TEXT NOT NULL DEFAULT 'live' CHECK (delay_fallback IN ('live', 'stop')),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
