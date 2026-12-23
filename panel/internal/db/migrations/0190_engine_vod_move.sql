-- A new home for a VOD file on the stream servers (#34): when its home
-- server is lost for good (the admin's "Move", or by itself after
-- engine_vod_move_days away), another server with a library copies the
-- file from one that has it (a mirror, or the home while it is there) and
-- becomes its home. move_to is the server copying it now; left lists the
-- copies on former homes ("<server id>/<file id>"), deleted there once the
-- server is back.
ALTER TABLE engine_vod_files
    ADD COLUMN move_to INT REFERENCES engine_servers (id) ON DELETE SET NULL,
    ADD COLUMN left_copies TEXT[] NOT NULL DEFAULT '{}';
