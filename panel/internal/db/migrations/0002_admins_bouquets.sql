-- Admin accounts (panel login), bouquet ordering.

CREATE TABLE admins (
    id              BIGSERIAL PRIMARY KEY,
    username        TEXT NOT NULL UNIQUE CHECK (username ~ '^[a-zA-Z0-9_.-]{3,32}$'),
    email           TEXT NOT NULL UNIQUE CHECK (email = lower(email) AND position('@' IN email) > 1),
    password        TEXT NOT NULL,                     -- bcrypt hash
    role            TEXT NOT NULL DEFAULT 'admin' CHECK (role IN ('owner', 'admin', 'viewer')),
    disabled        BOOLEAN NOT NULL DEFAULT false,
    totp_secret     TEXT,                              -- AES-GCM encrypted with SECRET_KEY
    totp_enabled    BOOLEAN NOT NULL DEFAULT false,
    totp_last_step  BIGINT  NOT NULL DEFAULT 0,        -- replay protection
    recovery_codes  TEXT[]  NOT NULL DEFAULT '{}',     -- sha256 hashes of unused codes
    lang_preference TEXT    NOT NULL DEFAULT 'en',
    last_login_at   TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE bouquets ADD COLUMN sort_order INT NOT NULL DEFAULT 0;
CREATE INDEX user_bouquets_bouquet_idx ON user_bouquets (bouquet_id);
CREATE INDEX streams_category_idx ON streams (category_id);
