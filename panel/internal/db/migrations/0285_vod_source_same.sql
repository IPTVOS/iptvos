-- The operator said that the link is this title's whatever the playlist calls
-- it: its empty source_name is no sign of a title from before the names were
-- recorded.
ALTER TABLE vod_files ADD COLUMN IF NOT EXISTS source_same BOOLEAN NOT NULL DEFAULT false;
