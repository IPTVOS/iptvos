-- Adult Content: when ThePornDB was last asked about a title or a scene.
ALTER TABLE vod_items ADD COLUMN IF NOT EXISTS tpdb_at TIMESTAMPTZ;
ALTER TABLE vod_episodes ADD COLUMN IF NOT EXISTS tpdb_at TIMESTAMPTZ;
