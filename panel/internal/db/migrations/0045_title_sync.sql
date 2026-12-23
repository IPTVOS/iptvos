-- Title sync: a channel follows the name its provider gives it (opt-in per
-- channel). Every change is kept in the history (and can be restored).
ALTER TABLE streams ADD COLUMN name_sync BOOLEAN NOT NULL DEFAULT false;

CREATE TABLE stream_name_history (
    id          BIGSERIAL PRIMARY KEY,
    stream_id   BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    old_name    TEXT NOT NULL,
    new_name    TEXT NOT NULL,
    provider_id BIGINT REFERENCES providers(id) ON DELETE SET NULL,
    source      TEXT NOT NULL DEFAULT 'sync' CHECK (source IN ('sync', 'restore'))
);
CREATE INDEX stream_name_history_stream ON stream_name_history (stream_id, at DESC);
