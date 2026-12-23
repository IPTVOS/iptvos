-- Personal API keys of panel accounts (only a SHA-256 hash is stored).
CREATE TABLE api_keys (
    id           BIGSERIAL PRIMARY KEY,
    admin_id     BIGINT NOT NULL REFERENCES admins(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,
    hash         TEXT NOT NULL UNIQUE,
    read_only    BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_used_at TIMESTAMPTZ,
    last_ip      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX api_keys_admin ON api_keys (admin_id);
