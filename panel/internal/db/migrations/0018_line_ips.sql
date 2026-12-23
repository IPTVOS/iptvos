-- Where lines are used from: one row per line and IP, updated at most every
-- few minutes. Feeds the IP history and the account sharing detection.
CREATE TABLE line_ips (
    user_id    BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    ip         TEXT   NOT NULL,
    country    TEXT   NOT NULL DEFAULT '',
    user_agent TEXT   NOT NULL DEFAULT '',
    first_seen TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen  TIMESTAMPTZ NOT NULL DEFAULT now(),
    hits       INT    NOT NULL DEFAULT 1,
    PRIMARY KEY (user_id, ip)
);
CREATE INDEX line_ips_recent ON line_ips (user_id, last_seen DESC);
CREATE INDEX line_ips_last_seen ON line_ips (last_seen);
