-- Live streams on load balancers: a server with live streaming (MediaMTX +
-- FFmpeg next to the agent) serves the channels assigned to it. A channel
-- without servers stays on the main server. With several servers one of them
-- pulls the source and the others relay it; viewers go to the least busy one.
ALTER TABLE nodes ADD COLUMN live BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE nodes ADD COLUMN stream_url TEXT NOT NULL DEFAULT ''; -- players, e.g. https://lb1.example.com or http://203.0.113.5:8888

CREATE TABLE stream_servers (
    stream_id BIGINT NOT NULL REFERENCES streams(id) ON DELETE CASCADE,
    node_id   INT    NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
    PRIMARY KEY (stream_id, node_id)
);
CREATE INDEX stream_servers_node ON stream_servers (node_id);

-- The server that records the catch-up archive (one of the stream's servers;
-- NULL = the first one, or main without servers).
ALTER TABLE streams ADD COLUMN archive_node_id INT REFERENCES nodes(id) ON DELETE SET NULL;
