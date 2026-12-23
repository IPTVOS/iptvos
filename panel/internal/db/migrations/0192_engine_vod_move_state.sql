-- A VOD file's move state that outlives a panel restart (#94):
-- move_stopped is a move the admin stopped ("Stop moving") or one given up
-- after failed copies: it is not started again by itself while the home
-- stays lost; move_auto is a move started by itself (a lost home), dropped
-- when the home is back before the copy is ready.
ALTER TABLE engine_vod_files
    ADD COLUMN move_stopped BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN move_auto BOOLEAN NOT NULL DEFAULT false;
