-- Provider lines: what the provider's own panel reports about the account
-- (player_api user_info), what changed in the playlist at the last reload,
-- and the category mapping chosen at the last import (preselected next time).
ALTER TABLE providers
    ADD COLUMN acct_supported       BOOLEAN NOT NULL DEFAULT false, -- the line is an Xtream Codes one
    ADD COLUMN acct_auth            BOOLEAN NOT NULL DEFAULT false, -- the provider accepts the login
    ADD COLUMN acct_status          TEXT    NOT NULL DEFAULT '',    -- Active, Banned, Disabled, Expired …
    ADD COLUMN acct_max_connections INT     NOT NULL DEFAULT 0,     -- 0 = unknown
    ADD COLUMN acct_active_cons     INT     NOT NULL DEFAULT 0,     -- connections open on the line (all its users)
    ADD COLUMN acct_exp_date        TIMESTAMPTZ,                    -- NULL = unlimited (or unknown)
    ADD COLUMN acct_unlimited       BOOLEAN NOT NULL DEFAULT false, -- the provider reports no expiry
    ADD COLUMN acct_is_trial        BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN acct_checked_at      TIMESTAMPTZ,
    ADD COLUMN acct_error           TEXT    NOT NULL DEFAULT '',
    ADD COLUMN last_diff            JSONB,                          -- {added_count, removed_count, …, added: [{name, group, key}], …}
    ADD COLUMN last_diff_at         TIMESTAMPTZ,
    ADD COLUMN import_mapping       JSONB;                          -- [{name, type, target_category_id, target_name, …}]

-- The playlist as of the last reload, compact ([{k: url hash, n: name, g: group}]):
-- the next reload is compared against it. Never contains URLs or credentials.
CREATE TABLE provider_snapshots (
    provider_id BIGINT PRIMARY KEY REFERENCES providers (id) ON DELETE CASCADE,
    entries     JSONB NOT NULL,
    taken_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- A channel whose source entry disappeared from its provider's playlist
-- (set on reload, cleared when the entry is back or the source is replaced).
ALTER TABLE streams ADD COLUMN source_missing_at TIMESTAMPTZ;
