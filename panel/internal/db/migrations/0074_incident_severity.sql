-- Incidents get a severity (yellow "some things may be affected" / red
-- "critical") and, when the panel opened them itself (a server is down),
-- the source they belong to: one open incident per source, closed again when
-- the server is back.
ALTER TABLE ticket_incidents
    ADD COLUMN severity TEXT NOT NULL DEFAULT 'warning' CHECK (severity IN ('warning', 'critical')),
    ADD COLUMN source   TEXT NOT NULL DEFAULT '';   -- '' = created by the team, e.g. 'auto:servers'

CREATE UNIQUE INDEX ticket_incidents_open_source ON ticket_incidents (source) WHERE status = 'open' AND source <> '';
CREATE INDEX ticket_incidents_created ON ticket_incidents (created_at DESC);
