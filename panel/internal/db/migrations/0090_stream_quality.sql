-- Quality problems of running channels, derived from what the delivery hubs
-- see (package deliver, streamhealth): a row exists only while something is
-- wrong and is written on change only.
CREATE TABLE stream_quality (
    stream_id     BIGINT PRIMARY KEY REFERENCES streams(id) ON DELETE CASCADE,
    frozen        BOOLEAN NOT NULL DEFAULT false, -- no new video while the source is connected
    no_audio      BOOLEAN NOT NULL DEFAULT false, -- video only
    loops         INT     NOT NULL DEFAULT 0,     -- timestamp resets in the last 10 min (a looping clip / restarts)
    low_bitrate   BOOLEAN NOT NULL DEFAULT false,
    problem_since TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
