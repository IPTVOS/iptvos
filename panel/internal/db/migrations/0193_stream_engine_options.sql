-- A live channel's settings of the 2.0 plan §8 (#102): Generate PTS, Native
-- Frames, Stream All Codecs, Allow Recording, Direct Source / Stream, restart
-- on an FPS drop, Custom Channel SID, probesize, Auto-Restart, LLOD, Restart
-- on Edit (store.ChannelOptions). A missing field is its default, so '{}' is
-- every existing channel's "defaults".
ALTER TABLE streams ADD COLUMN engine_options JSONB NOT NULL DEFAULT '{}';
