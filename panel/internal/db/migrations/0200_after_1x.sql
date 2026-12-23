-- #132: what the 1.x streaming path left in the database that 2.0 does not
-- read (#126 / migration 0198 removed the path itself).

-- The 1.x servers of a channel (nodes) and the one that recorded its
-- catch-up: 2.0 keeps a channel's stream servers in engine_channel_servers
-- and its catch-up server in engine_channels.timeshift_server; a node is no
-- stream server, so nothing here carries over.
DROP TABLE IF EXISTS stream_servers;
ALTER TABLE streams DROP COLUMN IF EXISTS archive_node_id;

-- The start mode (always on / on demand): the stream servers start every
-- channel with its first viewer; a channel with catch-up runs all the time.
ALTER TABLE streams DROP COLUMN IF EXISTS on_demand;

-- A channel's 1.x delivery overrides (segment length, playlist length,
-- buffer, source timeout); its output formats (ts_output, hls_mode) and a
-- VOD stream's direct flag stay.
UPDATE streams SET delivery = delivery - 'segment_sec' - 'playlist_len' - 'buffer_sec' - 'source_timeout_sec'
 WHERE delivery ?| ARRAY['segment_sec', 'playlist_len', 'buffer_sec', 'source_timeout_sec'];

-- A file of an old folder library imported on a stream server (by its path
-- there) replaces the old library's file: its title keeps the movie or
-- episode the old file belonged to, and the old row goes once it is ready.
ALTER TABLE engine_vod_files ADD COLUMN replaces_file BIGINT REFERENCES vod_files (id) ON DELETE SET NULL;
CREATE INDEX engine_vod_files_replaces ON engine_vod_files (replaces_file) WHERE replaces_file IS NOT NULL;
