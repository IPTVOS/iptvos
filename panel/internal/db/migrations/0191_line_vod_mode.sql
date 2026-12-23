-- How a line's devices get movies and series on the stream servers (the
-- final plan, section 7): "direct" plays the file as it is, "variant" a
-- compatible copy when the file needs one (old set-top boxes, HEVC);
-- "auto" is variant for MAG lines and direct for the rest.
ALTER TABLE users ADD COLUMN vod_mode TEXT NOT NULL DEFAULT 'auto' CHECK (vod_mode IN ('auto', 'direct', 'variant'));
