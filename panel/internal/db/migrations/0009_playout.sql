-- 24/7 channels: a regular stream (source "playout:") that plays VOD files
-- from the load balancers in a fixed, looping order. The schedule is derived
-- from the epoch and the file durations, so the EPG is exact and the channel
-- can run on demand (it starts at the scheduled position).

ALTER TABLE vod_files ADD COLUMN IF NOT EXISTS duration_ms BIGINT NOT NULL DEFAULT 0; -- 0 = not probed yet, -1 = unreadable

CREATE TABLE playout_channels (
    stream_id  BIGINT PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    mode       TEXT NOT NULL DEFAULT 'auto' CHECK (mode IN ('auto', 'copy', 'transcode')),
    height     INT NOT NULL DEFAULT 720 CHECK (height IN (576, 720, 1080)),
    epoch      TIMESTAMPTZ NOT NULL DEFAULT now(),   -- position 0 of the loop
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE playout_items (
    stream_id  BIGINT NOT NULL REFERENCES playout_channels (stream_id) ON DELETE CASCADE,
    position   INT NOT NULL,
    item_id    BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    episode_id BIGINT REFERENCES vod_episodes (id) ON DELETE CASCADE,
    PRIMARY KEY (stream_id, position)
);
CREATE INDEX playout_items_item ON playout_items (item_id);
