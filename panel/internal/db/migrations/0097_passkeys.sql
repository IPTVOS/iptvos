-- Passkeys (WebAuthn) of the panel's accounts, several per account
-- (internal/adminauth/passkeys.go); the user handle the authenticators keep
-- is random, not the username.
ALTER TABLE admins ADD COLUMN IF NOT EXISTS webauthn_handle BYTEA;
CREATE UNIQUE INDEX IF NOT EXISTS admins_webauthn_handle ON admins (webauthn_handle) WHERE webauthn_handle IS NOT NULL;

CREATE TABLE IF NOT EXISTS admin_passkeys (
    id            BIGSERIAL PRIMARY KEY,
    admin_id      BIGINT NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
    name          TEXT NOT NULL,
    rp_id         TEXT NOT NULL,
    credential_id TEXT NOT NULL UNIQUE,        -- base64url
    credential    JSONB NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS admin_passkeys_admin ON admin_passkeys (admin_id);
