-- Header analysis of VOD files (codecs, profile, resolution, audio tracks) for
-- the 24/7 pre-check, and the preferred audio language of a 24/7 channel.
ALTER TABLE vod_files ADD COLUMN IF NOT EXISTS media JSONB; -- NULL = not analysed yet
ALTER TABLE playout_channels ADD COLUMN IF NOT EXISTS audio_lang TEXT NOT NULL DEFAULT ''; -- '' = first track, else ISO 639-2 (ger, eng …)
