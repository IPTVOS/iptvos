-- Files of the stream servers' libraries with something wrong: what their
-- home server found (missing, unreadable, changed, short, no_video, damaged;
-- '' = nothing), and a file imported to take another one's place: once it is
-- ready it plays the title, and the old file is deleted.
ALTER TABLE engine_vod_files
    ADD COLUMN IF NOT EXISTS fault        TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS fault_detail TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS fault_at     TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS replaces     BIGINT REFERENCES engine_vod_files (id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS engine_vod_files_fault ON engine_vod_files (item_id) WHERE fault <> '';
CREATE INDEX IF NOT EXISTS engine_vod_files_replaces ON engine_vod_files (replaces) WHERE replaces IS NOT NULL;
