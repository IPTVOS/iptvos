-- Rewards: a customer invites friends with a code (referred_by); the first
-- paid order of the friend rewards both; every paid order may add a share
-- (loyalty). The balance pays part of the next order. Rules live in
-- billing_config.rewards (JSON, internal/store.RewardConfig).
ALTER TABLE customers
    ADD COLUMN ref_code     TEXT UNIQUE,
    ADD COLUMN referred_by  BIGINT REFERENCES customers (id) ON DELETE SET NULL,
    ADD COLUMN reward_cents INT NOT NULL DEFAULT 0 CHECK (reward_cents >= 0),
    ADD COLUMN signup_ip    TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN reward_cents INT NOT NULL DEFAULT 0 CHECK (reward_cents >= 0);
ALTER TABLE billing_config ADD COLUMN rewards JSONB NOT NULL DEFAULT '{}';

CREATE TABLE reward_log (
    id          BIGSERIAL PRIMARY KEY,
    customer_id BIGINT NOT NULL REFERENCES customers (id) ON DELETE CASCADE,
    delta       INT    NOT NULL,
    balance     INT    NOT NULL,
    reason      TEXT   NOT NULL CHECK (reason IN ('referral', 'referred', 'loyalty', 'spent', 'released', 'manual')),
    order_id    BIGINT REFERENCES orders (id) ON DELETE SET NULL,
    other_id    BIGINT REFERENCES customers (id) ON DELETE SET NULL,   -- the friend (referral / referred)
    note        TEXT   NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX reward_log_customer ON reward_log (customer_id, created_at DESC);
CREATE INDEX reward_log_order ON reward_log (order_id) WHERE order_id IS NOT NULL;
