-- Custom channels play the files of the stream servers (engine_vod_files):
-- each title of a list is looked up by its movie or episode, and what is in
-- the file (mediainfo.Info; NULL = not reported yet) tells whether it can
-- play in the list.
ALTER TABLE engine_vod_files ADD COLUMN IF NOT EXISTS media JSONB;
CREATE INDEX IF NOT EXISTS engine_vod_files_ready_item ON engine_vod_files (item_id) WHERE state = 'ready';
CREATE INDEX IF NOT EXISTS engine_vod_files_ready_episode ON engine_vod_files (episode_id) WHERE state = 'ready';
