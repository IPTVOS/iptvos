-- Audit log: every change made in the panel (and sign-ins), kept for a
-- configurable number of days. Secrets are never stored in it.
CREATE TABLE audit_log (
    id          BIGSERIAL PRIMARY KEY,
    at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    actor_id    BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    actor       TEXT NOT NULL,                 -- username, "API token" or the login name tried
    role        TEXT NOT NULL DEFAULT '',
    ip          TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL,                 -- resource.verb, e.g. lines.update, auth.login_failed
    target_type TEXT NOT NULL DEFAULT '',
    target_id   TEXT NOT NULL DEFAULT '',
    target_name TEXT NOT NULL DEFAULT '',
    status      INT NOT NULL DEFAULT 0,        -- HTTP status of the change
    details     JSONB NOT NULL DEFAULT '{}'    -- request fields, secrets removed
);
CREATE INDEX audit_log_at_idx ON audit_log (at DESC);
CREATE INDEX audit_log_actor_idx ON audit_log (actor_id, at DESC);
CREATE INDEX audit_log_target_idx ON audit_log (target_type, target_id, at DESC);

-- Retention cleanups delete by age: make those scans cheap.
CREATE INDEX IF NOT EXISTS credit_log_created_idx ON credit_log (created_at);
CREATE INDEX IF NOT EXISTS downloads_updated_idx ON downloads (updated_at);
CREATE INDEX IF NOT EXISTS release_blocklist_created_idx ON release_blocklist (created_at);
