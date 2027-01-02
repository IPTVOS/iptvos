-- Planned recordings: a programme that has not begun yet is recorded when it
-- is on and becomes a title of a library (streamlink/planned.go).

-- What the guide says about an episode, when it says it: its season and
-- number (0: not said) and whether it is new (0: not said, 1: new, 2: a
-- repeat).
ALTER TABLE epg_programmes
    ADD COLUMN season  INT NOT NULL DEFAULT 0,
    ADD COLUMN episode INT NOT NULL DEFAULT 0,
    ADD COLUMN shown   SMALLINT NOT NULL DEFAULT 0;

-- A rule: every episode of a programme on a channel, by its title in the
-- guide. weekdays: 0 (Sunday) to 6, none: every day; from_minute, to_minute:
-- the programme starts between these minutes of the panel's day (NULL: at any
-- time; from > to: over midnight). keep: what is kept of its recordings
-- (all, days: keep_n days, last: the last keep_n episodes). keep_since: when
-- keep was last changed; only what the rule finished after that is deleted
-- by it (and what the operator named then: planned_recordings.expires).
-- viewers_first: a viewer's channel may take the recording's provider
-- connection. version: counts the changes, so two editors do not overwrite
-- each other.
CREATE TABLE recording_rules (
    id            BIGSERIAL PRIMARY KEY,
    stream_id     BIGINT NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    guide_title   TEXT NOT NULL,
    weekdays      SMALLINT[] NOT NULL DEFAULT '{}',
    from_minute   INT CHECK (from_minute BETWEEN 0 AND 1439),
    to_minute     INT CHECK (to_minute BETWEEN 0 AND 1439),
    only_new      BOOLEAN NOT NULL DEFAULT false,
    library_id    INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    title         TEXT NOT NULL,
    season        INT NOT NULL DEFAULT 1,
    pre_min       INT NOT NULL DEFAULT 2,
    post_min      INT NOT NULL DEFAULT 10,
    viewers_first BOOLEAN NOT NULL DEFAULT true,
    keep          TEXT NOT NULL DEFAULT 'all' CHECK (keep IN ('all', 'days', 'last')),
    keep_n        INT NOT NULL DEFAULT 0,
    keep_since    TIMESTAMPTZ NOT NULL DEFAULT now(),
    version       INT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- One planned recording. guide_title: it follows the guide's programme of
-- this title (guide_start: where the guide had it last); '': its times were
-- entered by hand. state: planned, recording, saving (the part becomes a
-- file), done, failed, cancelled. error: why it failed, or what is wrong
-- while it records. missing_sec: how much of its time the title lacks.
-- removed_at: its title was deleted by its rule's retention. fixed: its
-- times were set by hand, it does not follow the guide (any more). edited:
-- changed by hand, so a change of its rule leaves it alone. expires: the
-- operator said that the rule's "keep" may delete it though it is older than
-- the setting. A rule has one plan per programme (rule_id, guide_start).
CREATE TABLE planned_recordings (
    id            BIGSERIAL PRIMARY KEY,
    stream_id     BIGINT REFERENCES streams (id) ON DELETE SET NULL,
    channel_name  TEXT NOT NULL,
    rule_id       BIGINT REFERENCES recording_rules (id) ON DELETE SET NULL,
    library_id    INT REFERENCES vod_libraries (id) ON DELETE SET NULL,
    title         TEXT NOT NULL,
    year          INT NOT NULL DEFAULT 0,
    season        INT NOT NULL DEFAULT 0,
    episode       INT NOT NULL DEFAULT 0,
    sub_title     TEXT NOT NULL DEFAULT '',
    guide_title   TEXT NOT NULL DEFAULT '',
    guide_start   TIMESTAMPTZ,
    starts_at     TIMESTAMPTZ NOT NULL,
    ends_at       TIMESTAMPTZ NOT NULL,
    pre_min       INT NOT NULL DEFAULT 2,
    post_min      INT NOT NULL DEFAULT 10,
    viewers_first BOOLEAN NOT NULL DEFAULT true,
    state         TEXT NOT NULL DEFAULT 'planned' CHECK (state IN ('planned', 'recording', 'saving', 'done', 'failed', 'cancelled')),
    error         TEXT NOT NULL DEFAULT '',
    error_arg     TEXT NOT NULL DEFAULT '',
    server_id     INT,
    server_name   TEXT NOT NULL DEFAULT '',
    missing_sec   INT NOT NULL DEFAULT 0,
    file_id       BIGINT REFERENCES engine_vod_files (id) ON DELETE SET NULL,
    began_at      TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ,
    removed_at    TIMESTAMPTZ,
    fixed         BOOLEAN NOT NULL DEFAULT false,
    edited        BOOLEAN NOT NULL DEFAULT false,
    expires       BOOLEAN NOT NULL DEFAULT false,
    version       INT NOT NULL DEFAULT 1,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at)
);
CREATE INDEX planned_recordings_open_idx ON planned_recordings (starts_at) WHERE state IN ('planned', 'recording', 'saving');
CREATE INDEX planned_recordings_rule_idx ON planned_recordings (rule_id, starts_at) WHERE rule_id IS NOT NULL;
CREATE UNIQUE INDEX planned_recordings_programme_idx ON planned_recordings (rule_id, guide_start) WHERE rule_id IS NOT NULL AND guide_start IS NOT NULL;
