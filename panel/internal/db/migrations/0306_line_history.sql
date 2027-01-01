-- What a line watched, kept only while the setting watch_history is on
-- (Settings › Data): a row per title or channel and stretch of time. Exactly
-- one of stream_id and item_id is set; episode_id 0: no episode. No address
-- is kept here (line_ips has those), and no adult content.
CREATE TABLE line_history (
    user_id    BIGINT      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stream_id  BIGINT      NOT NULL DEFAULT 0,
    item_id    BIGINT      NOT NULL DEFAULT 0,
    episode_id BIGINT      NOT NULL DEFAULT 0,
    started_at TIMESTAMPTZ NOT NULL,
    last_seen  TIMESTAMPTZ NOT NULL
);
-- last_seen moves every minute: it stays out of the index
CREATE INDEX line_history_line ON line_history (user_id, started_at DESC);
