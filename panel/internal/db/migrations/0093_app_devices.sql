-- App devices: the IPTV OS player app pairs a device to a line with a 6-digit
-- code (no username / password, no M3U). Own table – not a set-top box
-- (stb_devices): own badge, own filter, never in STB lists.
CREATE TABLE IF NOT EXISTS app_devices (
    id            BIGSERIAL PRIMARY KEY,
    user_id       BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    device_id     TEXT NOT NULL UNIQUE,                 -- 0E-6E-00-XX-XX-XX (the tenant's prefix + the device's octets)
    name          TEXT NOT NULL DEFAULT '',
    model         TEXT NOT NULL DEFAULT '',
    app_version   TEXT NOT NULL DEFAULT '',
    token_hash    TEXT NOT NULL UNIQUE,                 -- sha256 of the device session token
    status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at  TIMESTAMPTZ,
    last_ip       TEXT NOT NULL DEFAULT '',
    last_country  TEXT NOT NULL DEFAULT '',
    paired_by     TEXT NOT NULL DEFAULT 'customer' CHECK (paired_by IN ('customer', 'admin', 'reseller')),
    paired_by_id  BIGINT
);
CREATE INDEX IF NOT EXISTS app_devices_user_idx ON app_devices (user_id);

-- Device slots: a package's number of app devices (0 = same as
-- max_connections) and a line's override (0 = the package's).
ALTER TABLE packages ADD COLUMN IF NOT EXISTS max_devices INT NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS max_devices INT NOT NULL DEFAULT 0;

-- The licence carries the tenant's device-id prefix (assigned by the vendor).
ALTER TABLE license ADD COLUMN IF NOT EXISTS device_prefix TEXT NOT NULL DEFAULT '';
