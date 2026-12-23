-- The admins' own SSH keys: the panel puts them on every server it manages
-- (load balancers set up over SSH), so people can log in themselves after
-- password logins were switched off. Public keys only – the private part
-- never reaches the panel.
CREATE TABLE IF NOT EXISTS admin_ssh_keys (
    id          SERIAL PRIMARY KEY,
    name        TEXT NOT NULL,
    public      TEXT NOT NULL UNIQUE,   -- authorized_keys line without comment
    fingerprint TEXT NOT NULL,
    created_by  TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
