-- The status page's own checks (#187, plan 24): one row per component
-- (panel, live, vod, epg, shop, servers, server:<id>) with the operator's
-- public name, its place and whether it is shown, and the check state
-- between two checks (internal/statuspage). ops_key is the operations
-- incident the team was told with (one of its own, status:<key>, or an
-- earlier one it was linked to); incident_id the public incident.
CREATE TABLE status_components (
    key          TEXT PRIMARY KEY,
    public_name  TEXT NOT NULL DEFAULT '',
    hidden       BOOLEAN NOT NULL DEFAULT false,
    position     INT NOT NULL DEFAULT 0,
    state        TEXT NOT NULL DEFAULT 'ok' CHECK (state IN ('ok', 'degraded', 'outage', 'maintenance')),
    last_result  TEXT NOT NULL DEFAULT 'ok',
    fails        INT NOT NULL DEFAULT 0,
    goods        INT NOT NULL DEFAULT 0,
    fail_since   TIMESTAMPTZ,
    last_check   TIMESTAMPTZ,
    ops_key      TEXT NOT NULL DEFAULT '',
    ops_own      BOOLEAN NOT NULL DEFAULT false,
    incident_id  BIGINT REFERENCES ticket_incidents (id) ON DELETE SET NULL,
    retired      BOOLEAN NOT NULL DEFAULT false, -- no longer checked (a removed server, the shop switched off): not shown
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- The public states over time: the 90 days of bars and the uptime.
CREATE TABLE status_periods (
    id         BIGSERIAL PRIMARY KEY,
    component  TEXT NOT NULL,
    state      TEXT NOT NULL CHECK (state IN ('degraded', 'outage')),
    started_at TIMESTAMPTZ NOT NULL,
    ended_at   TIMESTAMPTZ
);
CREATE INDEX status_periods_component ON status_periods (component, started_at);

-- Maintenance, announced ahead (announce_from; NULL: at once). components
-- empty: everything. state: scheduled → running → done, or cancelled.
-- broadcast: the apps' broadcast message says it while it is announced;
-- broadcast_was is the message before, put back at the end.
CREATE TABLE status_maintenance (
    id            BIGSERIAL PRIMARY KEY,
    title         TEXT NOT NULL,
    body          TEXT NOT NULL DEFAULT '',
    components    TEXT[] NOT NULL DEFAULT '{}',
    starts_at     TIMESTAMPTZ NOT NULL,
    ends_at       TIMESTAMPTZ NOT NULL,
    announce_from TIMESTAMPTZ,
    state         TEXT NOT NULL DEFAULT 'scheduled' CHECK (state IN ('scheduled', 'running', 'done', 'cancelled')),
    broadcast     BOOLEAN NOT NULL DEFAULT false,
    broadcast_set TEXT,
    broadcast_was TEXT,
    emergency     BOOLEAN NOT NULL DEFAULT false,
    created_by    TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at    TIMESTAMPTZ,
    ended_at      TIMESTAMPTZ,
    CHECK (ends_at > starts_at)
);
CREATE INDEX status_maintenance_open ON status_maintenance (state, starts_at);

-- Public updates of an incident (the explanation customers read, apart from
-- the team's notes): newest last.
CREATE TABLE ticket_incident_updates (
    id          BIGSERIAL PRIMARY KEY,
    incident_id BIGINT NOT NULL REFERENCES ticket_incidents (id) ON DELETE CASCADE,
    body        TEXT NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX ticket_incident_updates_incident ON ticket_incident_updates (incident_id, id);

-- The status page's checks take over the stream servers' public incidents
-- of the status watch (#131: "some/all stream servers away" after 3 min):
-- the open ones end here, the new rule (10 min, 3 checks) opens them anew.
UPDATE ticket_incidents SET status = 'resolved', resolved_at = now()
WHERE status = 'open' AND source IN ('auto:servers', 'auto:main');
