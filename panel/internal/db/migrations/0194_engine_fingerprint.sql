-- The fingerprint on 2.0 (#108): the channels whose viewers carry the
-- invisible mark of their line, and the visible fingerprints (a text in
-- the picture for one line on one channel, until a time).
CREATE TABLE engine_fingerprint_channels (
    stream_id  BIGINT PRIMARY KEY REFERENCES streams (id) ON DELETE CASCADE,
    by_admin   TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE engine_fingerprint_overlays (
    line_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    stream_id  BIGINT NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    text       TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 60),
    size       TEXT NOT NULL CHECK (size IN ('small', 'medium', 'large')),
    position   TEXT NOT NULL CHECK (position IN ('moving', 'top-left', 'top-right', 'bottom-left', 'bottom-right', 'center')),
    opacity    INT NOT NULL CHECK (opacity BETWEEN 20 AND 100),
    period     INT NOT NULL CHECK (period BETWEEN 10 AND 600),
    visible    INT NOT NULL CHECK (visible BETWEEN 3 AND 7),
    until      TIMESTAMPTZ NOT NULL,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (line_id, stream_id)
);
