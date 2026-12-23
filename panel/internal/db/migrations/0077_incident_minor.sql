-- A third severity: "minor" (light green) – one server is down, most things work.
ALTER TABLE ticket_incidents DROP CONSTRAINT ticket_incidents_severity_check;
ALTER TABLE ticket_incidents ADD CONSTRAINT ticket_incidents_severity_check CHECK (severity IN ('minor', 'warning', 'critical'));
