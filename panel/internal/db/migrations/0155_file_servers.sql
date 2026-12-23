-- The servers a remote title plays through (#516): a film moved from a VOD
-- stream keeps the stream's load balancers, and plays only through them
-- (remote_mode 'servers'); none = the main server, as for the stream.
ALTER TABLE vod_files ADD COLUMN server_ids INT[] NOT NULL DEFAULT '{}';
