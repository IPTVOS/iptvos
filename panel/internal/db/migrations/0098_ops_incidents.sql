-- Operations incidents (internal/notify/incidents.go) – for the team, apart
-- from the status page's incidents for the customers (ticket_incidents): a problem the panel noticed – a
-- server, a domain, a channel, a provider – from the first alert until it is
-- over, with who looked at it and what was done.
CREATE TABLE IF NOT EXISTS ops_incidents (
    id              BIGSERIAL PRIMARY KEY,
    key             TEXT NOT NULL,                  -- what it is about (one open incident per key)
    type            TEXT NOT NULL,                  -- health | stream …
    level           TEXT NOT NULL,                  -- warning | critical (the highest seen)
    title_key       TEXT NOT NULL,                  -- i18n key of the first alert
    args            JSONB NOT NULL DEFAULT '{}',
    link            TEXT NOT NULL DEFAULT '',
    state           TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'acknowledged', 'resolved')),
    opened_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    occurrences     INT NOT NULL DEFAULT 1,
    resolve_after_s INT NOT NULL DEFAULT 7200,      -- closes by itself when not seen again for so long; -1 = only when resolved
    ack_at          TIMESTAMPTZ,
    ack_by          TEXT NOT NULL DEFAULT '',
    resolved_at     TIMESTAMPTZ,
    resolved_by     TEXT NOT NULL DEFAULT '',       -- auto | the account
    reminded_at     TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS ops_incidents_open_key ON ops_incidents (key) WHERE state <> 'resolved';
CREATE INDEX IF NOT EXISTS ops_incidents_opened ON ops_incidents (opened_at DESC);

CREATE TABLE IF NOT EXISTS ops_incident_notes (
    id          BIGSERIAL PRIMARY KEY,
    incident_id BIGINT NOT NULL REFERENCES ops_incidents(id) ON DELETE CASCADE,
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    kind        TEXT NOT NULL,                      -- opened | escalated | acknowledged | note | resolved | auto_resolved | reminded
    actor       TEXT NOT NULL DEFAULT '',
    text        TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS ops_ops_incident_notes_incident ON ops_incident_notes (incident_id, id);
