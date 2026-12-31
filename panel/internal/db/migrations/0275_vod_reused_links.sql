-- The provider's playlist gives the link of this film or episode to another
-- one by now: the file is kept, but it does not play.
ALTER TABLE vod_files ADD COLUMN IF NOT EXISTS source_reused BOOLEAN NOT NULL DEFAULT false;
