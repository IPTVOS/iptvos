-- Channels sent on to other platforms over RTMP (streamlink/push.go). The
-- stream key is sealed with SECRET_KEY.
CREATE TABLE engine_channel_pushes (
    id             BIGSERIAL PRIMARY KEY,
    stream_id      BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,
    stream_key_enc TEXT NOT NULL,
    enabled        BOOLEAN NOT NULL DEFAULT true,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX engine_channel_pushes_stream ON engine_channel_pushes (stream_id);
