-- E-mails that were not sent: who misses one, what it was and what the mail
-- server said (Settings > E-mail). The panel keeps the last 500 of 30 days.
CREATE TABLE IF NOT EXISTS mail_failures (
    id        BIGSERIAL PRIMARY KEY,
    at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    recipient TEXT NOT NULL,
    category  TEXT NOT NULL DEFAULT '',
    error     TEXT NOT NULL
);
