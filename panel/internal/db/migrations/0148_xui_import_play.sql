-- XUI importer: playing by an XUI id. A device that saved a movie, an episode
-- or a channel under its XUI id (/movie/<user>/<pass>/<id>.mkv) is sent to
-- the title or channel it became here: the play handler looks the id up by
-- kind when no record here has it (kinds movie, episode, stream).
CREATE INDEX xui_import_map_xui ON xui_import_map (kind, xui_id);
