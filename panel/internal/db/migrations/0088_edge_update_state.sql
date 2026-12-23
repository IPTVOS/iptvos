-- What became of the last update command an edge got (shown under Servers).
ALTER TABLE edges ADD COLUMN update_error TEXT NOT NULL DEFAULT '', ADD COLUMN update_at TIMESTAMPTZ;
