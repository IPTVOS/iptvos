-- Per-channel stream servers of the 2.0 engine (#52, K-219/K-220): an
-- ordered list (the order is the priority: the first online server holds
-- the source), an is_source flag that comes before the order, the source
-- mode, the viewer distribution, parent pins (levels 3-4) and the
-- timeshift and thumbnail servers. A channel without a list runs on every
-- server, the first one by id holding the source.
CREATE TABLE engine_channels (
    stream_id        BIGINT PRIMARY KEY REFERENCES streams(id) ON DELETE CASCADE,
    source_mode      TEXT NOT NULL DEFAULT 'single' CHECK (source_mode IN ('single', 'multi')),
    distribution     TEXT NOT NULL DEFAULT '' CHECK (distribution IN ('', 'weighted', 'strict_rr')), -- '': the engine's setting
    timeshift_server INT REFERENCES engine_servers(id) ON DELETE SET NULL,
    thumbnail_server INT REFERENCES engine_servers(id) ON DELETE SET NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE engine_channel_servers (
    stream_id BIGINT NOT NULL REFERENCES engine_channels(stream_id) ON DELETE CASCADE,
    server_id INT NOT NULL REFERENCES engine_servers(id) ON DELETE CASCADE,
    position  INT NOT NULL,                                          -- the priority, 0 first
    is_source BOOLEAN NOT NULL DEFAULT false,
    parent_id INT REFERENCES engine_servers(id) ON DELETE SET NULL,  -- pulls from this server instead of the source node
    PRIMARY KEY (stream_id, server_id),
    CHECK (parent_id IS DISTINCT FROM server_id)
);
CREATE UNIQUE INDEX engine_channel_servers_source ON engine_channel_servers (stream_id) WHERE is_source;

-- Where the other servers reach a server's relay listener (host:port); empty:
-- the host and port of its play address (443 for https).
ALTER TABLE engine_servers ADD COLUMN relay_addr TEXT NOT NULL DEFAULT '';
