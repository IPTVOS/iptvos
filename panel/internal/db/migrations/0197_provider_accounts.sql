-- The provider account pool (2.0, #119, plan 21 §3.1): more logins of the
-- same provider besides its own line (the login in its playlist URL). Each
-- has its own connection limit; a channel start takes a connection of an
-- account with room, and its source URL is opened with that account's login.
-- The password is sealed with SECRET_KEY like the provider's URL.
CREATE TABLE provider_accounts (
    id              BIGSERIAL PRIMARY KEY,
    provider_id     BIGINT NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    username        TEXT   NOT NULL CHECK (username <> ''),
    password_enc    TEXT   NOT NULL,
    max_connections INT    NOT NULL DEFAULT 1 CHECK (max_connections >= 1),
    enabled         BOOLEAN NOT NULL DEFAULT true,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (provider_id, username)
);
