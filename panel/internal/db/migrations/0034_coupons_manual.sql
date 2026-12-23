-- Coupons, manual payments (bank transfer, PayPal …: the team confirms them)
-- and renewal reminders.
CREATE TABLE coupons (
    id             SERIAL PRIMARY KEY,
    code           TEXT NOT NULL CHECK (code ~ '^[A-Z0-9_-]{3,40}$'),
    kind           TEXT NOT NULL CHECK (kind IN ('percent', 'fixed')),
    value          INT  NOT NULL CHECK (value > 0),       -- percent (1-100) or cents
    scope          TEXT NOT NULL DEFAULT 'all' CHECK (scope IN ('all', 'credits', 'renew', 'shop')),
    max_uses       INT  NOT NULL DEFAULT 0 CHECK (max_uses >= 0),  -- 0 = unlimited
    used           INT  NOT NULL DEFAULT 0,
    once_per_buyer BOOLEAN NOT NULL DEFAULT true,
    valid_until    TIMESTAMPTZ,
    enabled        BOOLEAN NOT NULL DEFAULT true,
    note           TEXT NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX coupons_code ON coupons (code);

ALTER TABLE orders
    ADD COLUMN coupon_id      INT REFERENCES coupons(id) ON DELETE SET NULL,
    ADD COLUMN discount_cents INT  NOT NULL DEFAULT 0,
    ADD COLUMN method         TEXT NOT NULL DEFAULT 'btcpay' CHECK (method IN ('btcpay', 'manual', 'free'));

ALTER TABLE billing_config
    ADD COLUMN manual_enabled BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN manual_info    TEXT    NOT NULL DEFAULT '',  -- payment details shown to the buyer
    ADD COLUMN reminder_days  INT     NOT NULL DEFAULT 3 CHECK (reminder_days BETWEEN 0 AND 30);

-- One reminder per line and expiry date.
CREATE TABLE renewal_reminders (
    user_id  BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    exp_date TIMESTAMPTZ NOT NULL,
    sent_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, exp_date)
);
