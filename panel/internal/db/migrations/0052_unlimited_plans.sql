-- Unlimited reseller plans: instead of paying credits per line, an account
-- pays a monthly fee (in credits, from its balance) and creates lines of any
-- length for free – up to the plan's number of active lines, for its whole
-- tree (sub-accounts included). Not paid on time: after a grace period every
-- line of the tree stops playing until it is paid. An account never goes
-- back to credits by itself (that would allow year-long lines first and
-- credits after): only the operator ends a plan.

CREATE TABLE unlimited_plans (
    id                SERIAL PRIMARY KEY,
    name              TEXT    NOT NULL,
    max_lines         INT     NOT NULL CHECK (max_lines > 0),          -- active lines of the whole tree
    included_subs     INT     NOT NULL DEFAULT 0 CHECK (included_subs >= 0),
    extra_sub_credits INT     NOT NULL DEFAULT 0 CHECK (extra_sub_credits >= 0), -- per month and sub-account above the included
    monthly_credits   INT     NOT NULL CHECK (monthly_credits > 0),
    description       TEXT    NOT NULL DEFAULT '',
    enabled           BOOLEAN NOT NULL DEFAULT true,
    sort_order        INT     NOT NULL DEFAULT 0,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE account_plans (
    account_id    BIGINT PRIMARY KEY REFERENCES admins(id) ON DELETE CASCADE,
    plan_id       INT    NOT NULL REFERENCES unlimited_plans(id) ON DELETE RESTRICT,
    status        TEXT   NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'overdue', 'suspended')),
    paid_until    TIMESTAMPTZ NOT NULL,
    overdue_since TIMESTAMPTZ,
    reminded_for  TIMESTAMPTZ,  -- the paid_until a "balance too low" reminder was sent for
    started_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX account_plans_due ON account_plans (paid_until);
