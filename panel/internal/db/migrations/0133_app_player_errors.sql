-- The player errors an app device reports (IPT-264, POST /app/v1/metrics):
-- one row per error the app's player hit – ExoPlayer's error code and name,
-- the stream format and what was playing. at is the device's clock (clamped
-- to the server's when out of range). ms_since_start / ms_since_last_frame:
-- -1 = the app did not know. A device keeps its newest 50 (store.AddPlayerErrors).
CREATE TABLE app_device_player_errors (
    id                  BIGSERIAL PRIMARY KEY,
    device_id           BIGINT NOT NULL REFERENCES app_devices(id) ON DELETE CASCADE,
    at                  TIMESTAMPTZ NOT NULL,
    code                INT NOT NULL DEFAULT 0,
    code_name           TEXT NOT NULL DEFAULT '',
    format              TEXT NOT NULL DEFAULT '', -- ts | hls | file | ''
    kind                TEXT NOT NULL DEFAULT '', -- live | vod | series | catchup | ''
    item_id             BIGINT NOT NULL DEFAULT 0,
    ms_since_start      BIGINT NOT NULL DEFAULT -1,
    ms_since_last_frame BIGINT NOT NULL DEFAULT -1,
    app_version         TEXT NOT NULL DEFAULT ''
);
CREATE INDEX app_device_player_errors_device ON app_device_player_errors (device_id, at DESC);
CREATE INDEX app_device_player_errors_at ON app_device_player_errors (at);
