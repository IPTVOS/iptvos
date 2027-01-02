-- Arrival statistics (Monitor › Reach): of the viewers Main sent to a
-- stream server, how many arrived there, per viewer network (ASN and
-- country), server and quarter of an hour. Counts of different lines only: no
-- viewer address, no line. asn 0 with country '': the networks too small for
-- a row of their own in that quarter, together. delay_ms is the sum over the
-- arrived. held: a finding was open, so the quarter is not part of what is
-- usual for the network. Kept 30 days.
CREATE TABLE reach_quarters (
    server_id INT         NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    asn       BIGINT      NOT NULL DEFAULT 0,
    country   TEXT        NOT NULL DEFAULT '',
    quarter   TIMESTAMPTZ NOT NULL,
    sent      INT         NOT NULL,
    arrived   INT         NOT NULL,
    delay_ms  BIGINT      NOT NULL DEFAULT 0,
    held      BOOLEAN     NOT NULL DEFAULT false,
    PRIMARY KEY (server_id, asn, country, quarter)
);
CREATE INDEX reach_quarters_quarter ON reach_quarters (quarter);

-- The networks' names as the panel's GeoIP database gave them last.
CREATE TABLE reach_networks (
    asn     BIGINT PRIMARY KEY,
    name    TEXT        NOT NULL,
    seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A finding: a network whose viewers arrive at a server clearly worse than
-- it used to and than the other networks do at the same time. state: worse
-- or gone (nearly none arrives); sent and arrived: the lines of the last ten
-- minutes it was judged by. lines: the lines whose last
-- start there did not arrive (at most 2000 are named; line_count is one more
-- when there are more).
-- others: the same network at the panel's other servers; checks: what the
-- panel and the other servers saw of the server's play addresses.
CREATE TABLE reach_findings (
    id         BIGSERIAL PRIMARY KEY,
    server_id  INT         NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    asn        BIGINT      NOT NULL,
    country    TEXT        NOT NULL DEFAULT '',
    network    TEXT        NOT NULL DEFAULT '',
    state      TEXT        NOT NULL CHECK (state IN ('worse', 'gone')),
    since      TIMESTAMPTZ NOT NULL,
    found_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ended_at   TIMESTAMPTZ,
    ended_why  TEXT        NOT NULL DEFAULT '' CHECK (ended_why IN ('', 'recovered', 'quiet', 'off')),
    sent       INT         NOT NULL DEFAULT 0,
    arrived    INT         NOT NULL DEFAULT 0,
    lines      BIGINT[]    NOT NULL DEFAULT '{}',
    line_count INT         NOT NULL DEFAULT 0,
    others     JSONB       NOT NULL DEFAULT '[]',
    checks     JSONB
);
CREATE UNIQUE INDEX reach_findings_open ON reach_findings (server_id, asn, country) WHERE ended_at IS NULL;
CREATE INDEX reach_findings_found ON reach_findings (found_at);

-- A note of the operator on the public status page for the customers of one
-- network ("Customers of …: we know that …"), written by hand: nothing
-- publishes one by itself. texts: language → text ('' is shown to every
-- other language). audience network: only visitors whose address belongs to
-- the network (asn, and country when set) see it.
CREATE TABLE status_notes (
    id         BIGSERIAL PRIMARY KEY,
    texts      JSONB       NOT NULL,
    asn        BIGINT      NOT NULL DEFAULT 0,
    country    TEXT        NOT NULL DEFAULT '',
    network    TEXT        NOT NULL DEFAULT '',
    audience   TEXT        NOT NULL DEFAULT 'all' CHECK (audience IN ('all', 'network')),
    ends_at    TIMESTAMPTZ NOT NULL,
    finding_id BIGINT REFERENCES reach_findings (id) ON DELETE SET NULL,
    created_by TEXT        NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (audience = 'all' OR asn > 0)
);
CREATE INDEX status_notes_ends ON status_notes (ends_at);
