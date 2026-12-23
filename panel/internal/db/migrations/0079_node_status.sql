-- What the servers' agents report (info: roots, disks, load, version, live;
-- the last error; when they were last reached) apart from the servers'
-- configuration in nodes. The configuration is set in the panel; the
-- status is written by whoever checks the servers – on a customer's own
-- streaming server (brain/edge split) these are two different places.
CREATE TABLE node_status (
    node_id      INT PRIMARY KEY REFERENCES nodes (id) ON DELETE CASCADE,
    info         JSONB NOT NULL DEFAULT '{}',
    last_error   TEXT NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ
);

INSERT INTO node_status (node_id, info, last_error, last_seen_at)
SELECT id, info, last_error, last_seen_at FROM nodes;

ALTER TABLE nodes DROP COLUMN info, DROP COLUMN last_error, DROP COLUMN last_seen_at;
