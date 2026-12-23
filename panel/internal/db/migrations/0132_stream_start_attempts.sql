-- The start attempts of each channel (IPT-152): the panel's Start / Restart,
-- the always-on warm-up, a refused source lookup, a skipped path sync, a
-- failed FFmpeg. reason is a code the panel translates (see store.Start*),
-- detail the server's own words. server_id 0 is the main server, -1 a server
-- the edge does not know. The same outcome again on the same server only
-- moves at and counts repeats (since: the first of them); a channel keeps its
-- last few attempts and the newest one of each server (store.NoteStart).
-- cleared: the path sync reached the server again – no longer why it is down.
CREATE TABLE stream_start_attempts (
    id        BIGSERIAL PRIMARY KEY,
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    server_id INT NOT NULL DEFAULT 0,
    since     TIMESTAMPTZ NOT NULL DEFAULT now(),
    at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    repeats   INT NOT NULL DEFAULT 1,
    ok        BOOLEAN NOT NULL,
    reason    TEXT NOT NULL DEFAULT '',
    detail    TEXT NOT NULL DEFAULT '',
    cleared   BOOLEAN NOT NULL DEFAULT false
);
CREATE INDEX stream_start_attempts_stream ON stream_start_attempts (stream_id, server_id, at DESC);
CREATE INDEX stream_start_attempts_at ON stream_start_attempts (at);
CREATE INDEX stream_start_attempts_open ON stream_start_attempts (server_id) WHERE NOT ok AND NOT cleared;
