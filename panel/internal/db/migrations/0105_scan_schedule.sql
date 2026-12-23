-- Folder scans on a schedule per library instead of every 15 minutes for
-- every folder: every N hours (0 = only by hand and after downloads), or once
-- a day at a set hour. Movies every 12 hours, series every 6 by default – a
-- download is added the moment it is imported, scans only catch what was put
-- in the folders by hand. The last scan's report stays with each folder.
ALTER TABLE vod_libraries
    ADD COLUMN IF NOT EXISTS scan_every INT NOT NULL DEFAULT 12, -- hours; 0 = off
    ADD COLUMN IF NOT EXISTS scan_hour  INT NOT NULL DEFAULT -1; -- with scan_every 24: the hour of the day (server time), -1 = any
UPDATE vod_libraries SET scan_every = 6 WHERE kind = 'series' AND scan_every = 12;

ALTER TABLE vod_roots
    ADD COLUMN IF NOT EXISTS last_scan JSONB NOT NULL DEFAULT '{}'; -- the last scan's report (only the last one is kept)
