-- A channel's own delivery: output formats (MPEG-TS / HLS / LL-HLS) and
-- segment length, playlist length and start buffer. Empty = the defaults in
-- Settings › Streaming.
ALTER TABLE streams ADD COLUMN delivery JSONB NOT NULL DEFAULT '{}';
