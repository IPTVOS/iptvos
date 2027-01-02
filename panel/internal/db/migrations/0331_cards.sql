-- Cards over the picture: a short text on top of a live channel, for an
-- announcement or for the reminder that a line ends soon (package cards).
-- Nothing is shown until the operator switches an announcement or the
-- reminder on.

-- An announcement. texts: language → text. audience: who sees it
-- ({"packages": [], "bouquets": [], "resellers": [], "servers": [],
-- "countries": [], "channels": []}; an empty list does not narrow).
CREATE TABLE cards (
    id         BIGSERIAL PRIMARY KEY,
    name       TEXT        NOT NULL,
    texts      JSONB       NOT NULL DEFAULT '{}',
    starts_at  TIMESTAMPTZ,
    ends_at    TIMESTAMPTZ,
    per_day    INT         NOT NULL DEFAULT 1 CHECK (per_day BETWEEN 1 AND 24),
    seconds    INT         NOT NULL DEFAULT 10 CHECK (seconds BETWEEN 5 AND 30),
    position   TEXT        NOT NULL DEFAULT 'bottom',
    enabled    BOOLEAN     NOT NULL DEFAULT false,
    audience   JSONB       NOT NULL DEFAULT '{}',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- What "so many times a day" needs, and nothing more: how often a line saw a
-- card on a day, and when last. card_id 0 is the renewal reminder. Rows of earlier days are
-- removed (no foreign key to cards: the reminder has no row there).
CREATE TABLE card_seen (
    card_id BIGINT NOT NULL,
    user_id BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    day     DATE   NOT NULL,
    n       INT    NOT NULL DEFAULT 1,
    at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (card_id, user_id, day)
);
CREATE INDEX card_seen_day_idx ON card_seen (day);

-- The count by card and day: lines that saw it (each once a day) and how
-- often it was shown to a line.
CREATE TABLE card_counts (
    card_id BIGINT NOT NULL,
    day     DATE   NOT NULL,
    viewers INT    NOT NULL DEFAULT 0,
    shows   INT    NOT NULL DEFAULT 0,
    PRIMARY KEY (card_id, day)
);

-- A reseller's own reminder text and renewal address for its lines.
CREATE TABLE card_reminders (
    admin_id   BIGINT PRIMARY KEY REFERENCES admins (id) ON DELETE CASCADE,
    texts      JSONB       NOT NULL DEFAULT '{}',
    url        TEXT        NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Lines, packages and resellers whose lines get no reminder.
CREATE TABLE card_reminder_off (
    kind   TEXT   NOT NULL CHECK (kind IN ('line', 'package', 'reseller')),
    ref_id BIGINT NOT NULL,
    PRIMARY KEY (kind, ref_id)
);
