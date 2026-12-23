-- Lines come in two kinds: "line" (username/password for apps, M3U, web
-- player) and "mag" (only the registered set-top boxes, via the own portal).
ALTER TABLE users ADD COLUMN kind TEXT NOT NULL DEFAULT 'line' CHECK (kind IN ('line', 'mag'));

-- Device binding: serial number and the box's hardware ID are bound on the
-- first sign-in (bound_at); a new box needs the one-time activation code.
ALTER TABLE stb_devices
    ADD COLUMN device_id       TEXT NOT NULL DEFAULT '',
    ADD COLUMN bound_at        TIMESTAMPTZ,
    ADD COLUMN activation_code TEXT NOT NULL DEFAULT '';

UPDATE stb_devices SET bound_at = COALESCE(last_seen_at, now()) WHERE serial <> '';
-- Lines that already have boxes become MAG lines.
UPDATE users SET kind = 'mag' WHERE id IN (SELECT user_id FROM stb_devices);
