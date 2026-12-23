-- Apps as a module of their own (apps phase 2). app_profiles is the panel's
-- copy of its branded apps (the vendor builds them; the 3-minute sync and
-- every list fill it) plus what the panel decides per app: the download
-- address customers get (an override of the vendor's), the Downloader code,
-- the oldest version allowed, the message in the app, and which app is the
-- default – the one customers of the operator (and of resellers without an
-- app of their own) get. vendor_app_id 0 is the panel's own manual profile:
-- a self-hosted panel (no vendor) keeps its download link, versions, code and
-- message there; a hosted panel moves them onto a vendor app at the first
-- sync and drops the row.
CREATE TABLE IF NOT EXISTS app_profiles (
    vendor_app_id          BIGINT PRIMARY KEY,                    -- the vendor's app id; 0 = the manual profile
    application_id         TEXT NOT NULL DEFAULT '',              -- the Android package id (what an app sends as X-App-Id)
    slug                   TEXT NOT NULL DEFAULT '',
    name                   TEXT NOT NULL DEFAULT '',
    owner_account_id       BIGINT REFERENCES admins (id) ON DELETE SET NULL,  -- the reseller account that owns the app (NULL = the operator)
    is_default             BOOLEAN NOT NULL DEFAULT false,
    latest_version         TEXT NOT NULL DEFAULT '',              -- the vendor's latest build (manual profile: typed)
    download_url           TEXT NOT NULL DEFAULT '',              -- the vendor's latest.apk (manual profile: '')
    download_url_override  TEXT NOT NULL DEFAULT '',              -- the operator's own address instead ('' = the vendor's)
    downloader_code        TEXT NOT NULL DEFAULT '',              -- the Downloader app's short code of the download link
    min_version            TEXT NOT NULL DEFAULT '',              -- older apps are asked to update ('' = any)
    motd                   TEXT NOT NULL DEFAULT '',              -- the message shown in the app
    status                 TEXT NOT NULL DEFAULT '',              -- ready | building | never_built | failed | manual
    key_pushed             BOOLEAN NOT NULL DEFAULT false,        -- the vendor holds this app's per-app config key
    updated_at             TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- one default; one profile per package id
CREATE UNIQUE INDEX IF NOT EXISTS app_profiles_default_idx ON app_profiles ((1)) WHERE is_default;
CREATE UNIQUE INDEX IF NOT EXISTS app_profiles_application_id_idx ON app_profiles (application_id) WHERE application_id <> '';
CREATE INDEX IF NOT EXISTS app_profiles_owner_idx ON app_profiles (owner_account_id) WHERE owner_account_id IS NOT NULL;

-- Settings › Apps had one download link, latest / minimum version, Downloader
-- code and message for the whole panel: they become the manual profile, the
-- default until a vendor app takes over (the settings rows stay, unread).
INSERT INTO app_profiles (vendor_app_id, is_default, status, download_url_override, latest_version, min_version, motd, downloader_code)
SELECT 0, true, 'manual',
       COALESCE((SELECT value FROM settings WHERE key = 'app_download_url'), ''),
       COALESCE((SELECT value FROM settings WHERE key = 'app_latest_version'), ''),
       COALESCE((SELECT value FROM settings WHERE key = 'app_min_version'), ''),
       COALESCE((SELECT value FROM settings WHERE key = 'app_motd'), ''),
       COALESCE((SELECT value FROM settings WHERE key = 'app_downloader_code'), '')
WHERE NOT EXISTS (SELECT 1 FROM app_profiles);

-- Which app a device runs (its package id, sent as X-App-Id); NULL = an app
-- from before it said so.
ALTER TABLE app_devices ADD COLUMN IF NOT EXISTS app_id TEXT;
