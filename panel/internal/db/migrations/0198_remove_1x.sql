-- #61: the 1.x streaming path is gone (MediaMTX, the node agent, the customers'
-- streaming servers). Only what nothing of 2.0 reads goes; lines, streams,
-- sources, libraries, imports (XUI too), nodes and their library folders and
-- the settings 2.0 reads stay.

-- The data feed of the streaming servers (edges): the change triggers on the
-- replicated tables go with their function, then the log.
DROP FUNCTION IF EXISTS feed_log() CASCADE;
DROP TABLE IF EXISTS change_log;
DROP TABLE IF EXISTS feed_state;

-- The customers' streaming servers (edges): enrollments, commands, servers.
DROP TABLE IF EXISTS edge_enrollments;
DROP TABLE IF EXISTS edge_command_results;
DROP TABLE IF EXISTS edge_commands;
DROP TABLE IF EXISTS edges;

-- Transcoding profiles and the logo overlay of MediaMTX's ingest (plan §8:
-- not in the first 2.0 release; the 2.0 editor shows them as next release).
ALTER TABLE streams
    DROP COLUMN IF EXISTS transcode_profile_id,
    DROP COLUMN IF EXISTS overlay_logo,
    DROP COLUMN IF EXISTS overlay_position,
    DROP COLUMN IF EXISTS overlay_size,
    DROP COLUMN IF EXISTS overlay_opacity;
DROP TABLE IF EXISTS transcode_profiles;

-- Delivery groups and the delivery role of domains (1.x delivery domains per
-- group; 2.0 uses the play domain).
UPDATE domains SET roles = array_remove(roles, 'delivery') WHERE 'delivery' = ANY (roles);
-- a domain on a 1.x load balancer, or one that only delivered, has nothing to
-- serve now: it stays as a row, switched off (its DNS record is left alone).
UPDATE domains SET enabled = false WHERE node_id IS NOT NULL OR roles = '{}';
ALTER TABLE domains DROP COLUMN IF EXISTS group_id;
ALTER TABLE categories DROP COLUMN IF EXISTS delivery_group_id;
ALTER TABLE streams DROP COLUMN IF EXISTS delivery_group_id;
ALTER TABLE vod_libraries DROP COLUMN IF EXISTS delivery_group_id;
DROP TABLE IF EXISTS delivery_groups;

-- The 1.x start history and the delivery hubs' quality problems (2.0 keeps
-- its starts in engine_start_attempts).
DROP TABLE IF EXISTS stream_start_attempts;
DROP TABLE IF EXISTS stream_quality;

-- The engine mode setting (2.0 always).
DELETE FROM settings WHERE key = 'engine_mode';
