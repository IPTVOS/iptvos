-- Panel accounts become a hierarchy: staff (owner/admin/viewer), resellers
-- (sign up with us) and sub-resellers (created by a reseller, running under
-- the reseller's DNS). IPTV lines (table "users") belong to an account.

ALTER TABLE admins DROP CONSTRAINT admins_role_check;
ALTER TABLE admins ADD CONSTRAINT admins_role_check
    CHECK (role IN ('owner', 'admin', 'viewer', 'reseller', 'subreseller'));
ALTER TABLE admins ADD COLUMN parent_id BIGINT REFERENCES admins (id) ON DELETE RESTRICT;
ALTER TABLE admins ADD COLUMN credits INT NOT NULL DEFAULT 0 CHECK (credits >= 0);
ALTER TABLE admins ADD COLUMN dns TEXT NOT NULL DEFAULT '';          -- e.g. http://tv.reseller.com:8080
ALTER TABLE admins ADD COLUMN company TEXT NOT NULL DEFAULT '';
ALTER TABLE admins ADD COLUMN notes TEXT NOT NULL DEFAULT '';
ALTER TABLE admins ADD COLUMN email_verified BOOLEAN NOT NULL DEFAULT true;
CREATE INDEX admins_parent_idx ON admins (parent_id);
ALTER TABLE admins ADD CONSTRAINT admins_subreseller_parent
    CHECK (role <> 'subreseller' OR parent_id IS NOT NULL);

-- Packages: what a line costs and gets (duration, connections, bouquets).
CREATE TABLE packages (
    id              SERIAL PRIMARY KEY,
    name            TEXT NOT NULL UNIQUE,
    duration_days   INT  NOT NULL CHECK (duration_days > 0),
    max_connections INT  NOT NULL DEFAULT 1 CHECK (max_connections >= 0),
    credits         INT  NOT NULL DEFAULT 0 CHECK (credits >= 0),
    is_trial        BOOLEAN NOT NULL DEFAULT false,
    enabled         BOOLEAN NOT NULL DEFAULT true,
    sort_order      INT  NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE package_bouquets (
    package_id INT NOT NULL REFERENCES packages (id) ON DELETE CASCADE,
    bouquet_id INT NOT NULL REFERENCES bouquets (id) ON DELETE CASCADE,
    PRIMARY KEY (package_id, bouquet_id)
);

-- Lines: owner account, encrypted password (to show M3U links), package, notes.
ALTER TABLE users ADD COLUMN owner_id BIGINT REFERENCES admins (id) ON DELETE SET NULL;
ALTER TABLE users ADD COLUMN password_enc TEXT;
ALTER TABLE users ADD COLUMN package_id INT REFERENCES packages (id) ON DELETE SET NULL;
ALTER TABLE users ADD COLUMN notes TEXT NOT NULL DEFAULT '';
CREATE INDEX users_owner_idx ON users (owner_id);

-- Credit ledger: every balance change with who did it and why.
CREATE TABLE credit_log (
    id         BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    delta      INT    NOT NULL,
    balance    INT    NOT NULL,
    reason     TEXT   NOT NULL,          -- topup | transfer_in | transfer_out | line_create | line_extend | adjust
    note       TEXT   NOT NULL DEFAULT '',
    actor_id   BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    line_id    BIGINT REFERENCES users (id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX credit_log_account_idx ON credit_log (account_id, created_at DESC);

-- Adult content flag (no PIN lock yet; players get is_adult = 1).
ALTER TABLE categories ADD COLUMN is_adult BOOLEAN NOT NULL DEFAULT false;

INSERT INTO settings (key, value) VALUES ('registration_enabled', 'true') ON CONFLICT DO NOTHING;
