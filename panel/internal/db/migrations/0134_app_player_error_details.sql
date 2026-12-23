-- More about a player error the app reports (IPT-264, app 0.18.0): the HTTP
-- status of the request that failed (0 = no HTTP answer or not an HTTP
-- error), the silent reconnects of the item before it and the video decoder
-- in use ('' = none yet / an older app).
ALTER TABLE app_device_player_errors
    ADD COLUMN http_status INT NOT NULL DEFAULT 0,
    ADD COLUMN reconnects  INT NOT NULL DEFAULT 0,
    ADD COLUMN decoder     TEXT NOT NULL DEFAULT '';
