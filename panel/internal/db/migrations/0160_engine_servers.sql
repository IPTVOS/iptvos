-- Stream servers of the 2.0 engine (#45): agents in LB mode enrolled to this
-- panel (Main). The id is the LB id in its link certificate.
CREATE TABLE engine_servers (
    id               SERIAL PRIMARY KEY,
    name             TEXT NOT NULL,
    play_url         TEXT NOT NULL DEFAULT '',          -- where viewers are sent: https://host[:port]
    capacity         INT NOT NULL DEFAULT 0,            -- viewers it may hold (0: no limit)
    status           TEXT NOT NULL DEFAULT 'pending',   -- pending | active | cancelled
    cert_fp          TEXT NOT NULL DEFAULT '',          -- SHA-256 of its link certificate
    hmac_key_enc     TEXT NOT NULL DEFAULT '',          -- its line cache key, sealed with SECRET_KEY
    enrolled_at      TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_report_at   TIMESTAMPTZ,
    agent_version    TEXT NOT NULL DEFAULT '',
    protocol         INT NOT NULL DEFAULT 0,
    viewers          INT NOT NULL DEFAULT 0,
    sessions         INT NOT NULL DEFAULT 0,
    channels_running INT NOT NULL DEFAULT 0,
    draining         BOOLEAN NOT NULL DEFAULT false
);

-- A line whose access changes (status, expiry, password, connections) or that
-- is deleted is revoked on every stream server at once: the panel listens.
CREATE FUNCTION engine_line_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('engine_lines', OLD.id::text);
    RETURN NULL;
END $$;

CREATE TRIGGER engine_line_updated AFTER UPDATE ON users FOR EACH ROW
    WHEN (OLD.status IS DISTINCT FROM NEW.status OR OLD.exp_date IS DISTINCT FROM NEW.exp_date
          OR OLD.password IS DISTINCT FROM NEW.password
          OR OLD.max_connections IS DISTINCT FROM NEW.max_connections)
    EXECUTE FUNCTION engine_line_changed();

CREATE TRIGGER engine_line_deleted AFTER DELETE ON users FOR EACH ROW
    EXECUTE FUNCTION engine_line_changed();
