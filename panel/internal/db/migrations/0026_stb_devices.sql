-- MAG / set-top boxes linked to a line by MAC address (own portal at /c/).
CREATE TABLE stb_devices (
    id           BIGSERIAL PRIMARY KEY,
    user_id      BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    mac          TEXT   NOT NULL UNIQUE,          -- 00:1A:79:XX:XX:XX
    serial       TEXT   NOT NULL DEFAULT '',      -- bound on first login
    model        TEXT   NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ,
    last_ip      TEXT   NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX stb_devices_user ON stb_devices (user_id);
