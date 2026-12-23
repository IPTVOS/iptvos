-- Load balancers set up by the panel over SSH: the panel logs in once with the
-- password (never stored), installs its own SSH key and from then on manages
-- the agent (updates, restarts, library folders) with that key.

ALTER TABLE nodes
    ADD COLUMN IF NOT EXISTS managed       BOOLEAN NOT NULL DEFAULT false, -- installed and managed by the panel
    ADD COLUMN IF NOT EXISTS ssh_host      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ssh_port      INT NOT NULL DEFAULT 22,
    ADD COLUMN IF NOT EXISTS ssh_user      TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS ssh_host_key  TEXT NOT NULL DEFAULT '',        -- pinned on first connect (authorized_keys format)
    ADD COLUMN IF NOT EXISTS roots         TEXT NOT NULL DEFAULT '',        -- NODE_ROOTS of a managed agent: "id=/path;…"
    ADD COLUMN IF NOT EXISTS setup_status  TEXT NOT NULL DEFAULT '',        -- '' | running | done | failed
    ADD COLUMN IF NOT EXISTS setup_log     TEXT NOT NULL DEFAULT '';        -- last provisioning / update run

-- The panel's SSH identity (ed25519), private key sealed with SECRET_KEY.
CREATE TABLE panel_keys (
    name        TEXT PRIMARY KEY,
    private_enc TEXT NOT NULL,
    public      TEXT NOT NULL,          -- authorized_keys line
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
