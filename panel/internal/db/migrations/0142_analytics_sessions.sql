-- Traffic analytics, second model (analytics-spec.md): hits belong to a
-- session (the hits of one visitor on one site with no gap longer than 30
-- minutes). Existing hits stay as they are and have no session; the report
-- says from when sessions are counted.
--
-- A hit carries what its session knows (referrer, campaign tags, country,
-- device, browser, OS, language), so a breakdown reads one table. dc marks
-- hits from data-centre networks: stored, left out of the reports by default.
ALTER TABLE hits ADD COLUMN IF NOT EXISTS session BIGINT;
ALTER TABLE hits ADD COLUMN IF NOT EXISTS browser TEXT NOT NULL DEFAULT '';
ALTER TABLE hits ADD COLUMN IF NOT EXISTS os      TEXT NOT NULL DEFAULT '';
ALTER TABLE hits ADD COLUMN IF NOT EXISTS dc      BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS hits_site_session ON hits (site, session) WHERE session IS NOT NULL;

-- hit_sessions and not sessions: that name is the sign-in sessions' in the
-- vendor's schema, and both schemas keep the same names here.
CREATE TABLE IF NOT EXISTS hit_sessions (
    id         BIGINT PRIMARY KEY,           -- random
    site       TEXT NOT NULL,
    visitor    TEXT NOT NULL,                -- the daily hash
    started_at TIMESTAMPTZ NOT NULL,
    last_at    TIMESTAMPTZ NOT NULL,
    views      INT  NOT NULL DEFAULT 0,      -- page views
    events     INT  NOT NULL DEFAULT 0,      -- every other hit (a leave is none)
    entry_path TEXT NOT NULL DEFAULT '',
    exit_path  TEXT NOT NULL DEFAULT '',
    referrer   TEXT NOT NULL DEFAULT '',     -- of the first page view
    source     TEXT NOT NULL DEFAULT '',     -- the first tagged page view's utm_* tags
    medium     TEXT NOT NULL DEFAULT '',
    campaign   TEXT NOT NULL DEFAULT '',
    term       TEXT NOT NULL DEFAULT '',
    country    TEXT NOT NULL DEFAULT '',
    device     TEXT NOT NULL DEFAULT '',     -- mobile | tablet | desktop | '' (no width sent)
    browser    TEXT NOT NULL DEFAULT '',
    os         TEXT NOT NULL DEFAULT '',
    lang       TEXT NOT NULL DEFAULT '',
    dc         BOOLEAN NOT NULL DEFAULT false,
    marks      TEXT[] NOT NULL DEFAULT '{}', -- things counted once per session (a hero test seen)
    bounced    BOOLEAN GENERATED ALWAYS AS (views = 1 AND events = 0) STORED
);
CREATE INDEX IF NOT EXISTS hit_sessions_site_started ON hit_sessions (site, started_at);
CREATE INDEX IF NOT EXISTS hit_sessions_site_last    ON hit_sessions (site, last_at);
CREATE INDEX IF NOT EXISTS hit_sessions_visitor      ON hit_sessions (visitor, last_at);
