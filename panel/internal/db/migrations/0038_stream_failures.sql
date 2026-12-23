-- Every failed ingest (a channel went down / restarted), for "N failures in
-- the last 6 / 12 / 24 hours". Kept for 7 days.
CREATE TABLE stream_failures (
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    source    INT NOT NULL DEFAULT 0     -- 0 = main source, n = backup n
);
CREATE INDEX stream_failures_at ON stream_failures (at);
CREATE INDEX stream_failures_stream ON stream_failures (stream_id, at);
