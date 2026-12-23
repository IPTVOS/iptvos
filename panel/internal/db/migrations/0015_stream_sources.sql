-- Backup sources of a channel, tried in order when the main source
-- (streams.source_url) fails. Each source may come from another provider,
-- whose connection limit then applies.
CREATE TABLE stream_sources (
    id          BIGSERIAL PRIMARY KEY,
    stream_id   BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    sort_order  INT    NOT NULL DEFAULT 0,
    source_url  TEXT   NOT NULL,
    provider_id BIGINT REFERENCES providers(id) ON DELETE SET NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX stream_sources_stream ON stream_sources (stream_id, sort_order);
