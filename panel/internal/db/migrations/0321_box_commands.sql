-- Commands to set-top boxes and what a box keeps on the panel.
-- box_commands: what staff and resellers tell the box of a line to do
--   (reload its portal, restart, open a channel). A command is handed out
--   once: taken_at = when the box took it, done_at = when it said it did it,
--   result 'unsupported' = it said it cannot, 'gone' = the channel is no
--   longer in its list. not_before spreads the commands of a mass action
--   (job: its id) over time; one still untaken at expires_at never reached
--   a box, one with cancelled_at was withdrawn before. old_at: a box asked
--   that does not know commands yet.
-- box_settings: what the viewer chose on the box (language, tracks, view),
--   kept per box.
CREATE TABLE IF NOT EXISTS box_commands (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL CHECK (kind IN ('reload', 'restart', 'channel')),
    stream_id  BIGINT,
    label      TEXT NOT NULL DEFAULT '',
    sent_by    BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    not_before TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    taken_at   TIMESTAMPTZ,
    taken_by   TEXT NOT NULL DEFAULT '',
    done_at    TIMESTAMPTZ,
    result     TEXT NOT NULL DEFAULT '',
    old_at     TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    job        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS box_commands_user ON box_commands (user_id, id);
CREATE INDEX IF NOT EXISTS box_commands_old ON box_commands (expires_at);
CREATE INDEX IF NOT EXISTS box_commands_sent_by ON box_commands (sent_by);
CREATE INDEX IF NOT EXISTS box_commands_job ON box_commands (job) WHERE job <> '';
CREATE TABLE IF NOT EXISTS box_settings (
    device_id  BIGINT PRIMARY KEY REFERENCES stb_devices (id) ON DELETE CASCADE,
    settings   JSONB NOT NULL DEFAULT '{}',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
