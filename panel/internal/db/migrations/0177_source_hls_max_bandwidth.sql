-- The highest variant bandwidth (bits/s) a 2.0 stream server takes from an
-- HLS master playlist, per source (#92): the main source's on streams, a
-- backup's on stream_sources. NULL: the highest variant.
ALTER TABLE streams ADD COLUMN source_hls_max_bandwidth BIGINT CHECK (source_hls_max_bandwidth > 0);
ALTER TABLE stream_sources ADD COLUMN hls_max_bandwidth BIGINT CHECK (hls_max_bandwidth > 0);
