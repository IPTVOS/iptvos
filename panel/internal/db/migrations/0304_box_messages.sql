-- Messages on the screens of set-top boxes. box_messages: what staff and
-- resellers send to a line; delivered_at = when the line's box took it, one
-- still NULL at expires_at never came. box_notices: the texts of the panel itself
-- (the broadcast, the expiry notice) a line's box has shown, so that each is
-- shown once; key names the text (store.BroadcastNotice, store.ExpiryNotice).
CREATE TABLE IF NOT EXISTS box_messages (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    text         TEXT NOT NULL,
    sent_by      BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at   TIMESTAMPTZ NOT NULL,
    delivered_at TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS box_messages_user ON box_messages (user_id, id);
CREATE INDEX IF NOT EXISTS box_messages_old ON box_messages (expires_at);
CREATE INDEX IF NOT EXISTS box_messages_sent_by ON box_messages (sent_by);
CREATE TABLE IF NOT EXISTS box_notices (
    user_id  BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    key      TEXT NOT NULL,
    shown_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);
