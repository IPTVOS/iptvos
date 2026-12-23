-- Secret per-line portal URL for MAG lines: every MAG line gets a random
-- portal token, its boxes load http://<panel>/s/<token>/c/. A guessed MAC
-- is worthless without the URL; "Generate new" cuts off every box that still
-- uses the old one. Tokens are made in the application (crypto/rand) when a
-- line is created and lazily when an older line is first read.
ALTER TABLE users ADD COLUMN IF NOT EXISTS portal_token TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS users_portal_token_idx ON users (portal_token) WHERE portal_token IS NOT NULL;

-- The 6-digit activation code is gone; the column stays empty.
UPDATE stb_devices SET activation_code = '' WHERE activation_code <> '';

-- Existing installs with boxes keep the shared /c/ portal working until the
-- operator turns the per-line portal on (new installs start with it on).
INSERT INTO settings (key, value) SELECT 'stb_portal_per_line', 'false' WHERE EXISTS (SELECT 1 FROM stb_devices)
ON CONFLICT DO NOTHING;
