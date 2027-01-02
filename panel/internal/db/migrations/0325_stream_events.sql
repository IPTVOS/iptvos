-- Events of all channels and servers (Streams › Events): a source that
-- failed, a channel on its backup, no picture, a server that is away. One
-- row per problem and (kind, channel, server), not one per occurrence: a
-- channel that flaps counts up its row (hits) while the problem comes back
-- within a quarter of an hour. open: the problem is there now. The panel
-- writes in batches and caps the rows; the retention deletes the old ones
-- (Settings › Data, 14 days). No foreign keys: an event outlives its channel.
CREATE TABLE stream_events (
    id          BIGSERIAL PRIMARY KEY,
    kind        TEXT        NOT NULL,
    severity    TEXT        NOT NULL,
    stream_id   BIGINT      NOT NULL DEFAULT 0,
    server_id   INT         NOT NULL DEFAULT 0,
    provider_id BIGINT      NOT NULL DEFAULT 0,
    detail      TEXT        NOT NULL DEFAULT '',
    hits        INT         NOT NULL DEFAULT 1,
    first_at    TIMESTAMPTZ NOT NULL,
    last_at     TIMESTAMPTZ NOT NULL,
    ended_at    TIMESTAMPTZ,
    open        BOOLEAN     NOT NULL DEFAULT false
);
CREATE INDEX stream_events_last ON stream_events (open DESC, last_at DESC, id DESC);
CREATE INDEX stream_events_stream ON stream_events (stream_id, last_at DESC) WHERE stream_id <> 0;
CREATE INDEX stream_events_open ON stream_events (id) WHERE open;
