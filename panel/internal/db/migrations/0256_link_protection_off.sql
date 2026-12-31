-- The playlist link protection is enforced from this version on. Values
-- stored while it had no effect do not switch it on: once, at the update, it
-- is off, and the operator switches it on (Settings > Origin protection,
-- Settings > Playlist & API). Links with the user name in them stay.
UPDATE settings SET value = 'false' WHERE key = 'bind_token_ip' AND value <> 'false';
UPDATE settings SET value = 'play' WHERE key = 'playlist_links' AND value = 'token';
UPDATE settings SET value = '24' WHERE key = 'token_ttl_hours'
    AND CASE WHEN value ~ '^[0-9]{1,6}$' THEN value::int < 24 ELSE TRUE END;
