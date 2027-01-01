-- Lines a reseller account created or extended without a charge (unlimited
-- plan, package at 0 credits): the reseller reports count them beside the
-- charged ones in credit_log. action as credit_log.reason.
CREATE TABLE IF NOT EXISTS free_line_actions (
    id         BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    action     TEXT NOT NULL CHECK (action IN ('line_create', 'line_extend')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS free_line_actions_account ON free_line_actions (account_id, created_at);
