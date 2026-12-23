-- Movies and series of a library go through a delivery group too (the
-- library's, else the default group). Domain checks count failures in a row:
-- a domain is skipped only after two failed checks (no flapping on one timeout).
ALTER TABLE vod_libraries ADD COLUMN delivery_group_id INT REFERENCES delivery_groups (id) ON DELETE SET NULL;
ALTER TABLE domains ADD COLUMN fails INT NOT NULL DEFAULT 0;
