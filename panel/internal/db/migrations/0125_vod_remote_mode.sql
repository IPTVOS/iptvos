-- How a remote library's links are played: direct (the player fetches the
-- URL itself) or relay (the panel fetches it and passes the bytes on – for
-- sources locked to the panel's address, and players that cannot follow
-- a link elsewhere).
ALTER TABLE vod_libraries ADD COLUMN remote_mode TEXT NOT NULL DEFAULT 'direct' CHECK (remote_mode IN ('direct', 'relay'));
