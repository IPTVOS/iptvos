-- A channel whose source is the operator's own encoder (streams.source_url
-- 'ingest:srt' or 'ingest:rtmp'; streamlink/ingest.go): what the encoder must
-- show. The key and the passphrase are sealed with SECRET_KEY.
CREATE TABLE engine_channel_ingest (
    stream_id      BIGINT PRIMARY KEY REFERENCES streams(id) ON DELETE CASCADE,
    key_enc        TEXT NOT NULL,
    passphrase_enc TEXT NOT NULL DEFAULT '',
    latency_ms     INTEGER NOT NULL DEFAULT 0,
    allow          TEXT[] NOT NULL DEFAULT '{}',
    key_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
