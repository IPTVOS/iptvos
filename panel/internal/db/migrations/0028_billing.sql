-- Billing: payments through BTCPay Server for reseller credits, renewals of
-- the operator's own lines (customer area) and new lines from the shop.

-- Packages get a price in money (customers) next to their price in credits
-- (resellers); "in_shop" offers them in the shop and for renewals.
ALTER TABLE packages
    ADD COLUMN price_cents INT     NOT NULL DEFAULT 0 CHECK (price_cents >= 0),
    ADD COLUMN in_shop     BOOLEAN NOT NULL DEFAULT false;

-- Credit packs resellers can buy.
CREATE TABLE credit_packs (
    id          SERIAL PRIMARY KEY,
    name        TEXT    NOT NULL,
    credits     INT     NOT NULL CHECK (credits > 0),
    price_cents INT     NOT NULL CHECK (price_cents > 0),
    enabled     BOOLEAN NOT NULL DEFAULT true,
    sort_order  INT     NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE orders (
    id           BIGSERIAL PRIMARY KEY,
    ref          TEXT   NOT NULL UNIQUE,                  -- random, the customer's link to the order
    kind         TEXT   NOT NULL CHECK (kind IN ('credits', 'renew', 'line')),
    status       TEXT   NOT NULL DEFAULT 'pending'
                 CHECK (status IN ('pending', 'paid', 'expired', 'invalid', 'failed')),
    account_id   BIGINT REFERENCES admins(id) ON DELETE SET NULL,   -- credits: the buying reseller
    user_id      BIGINT REFERENCES users(id) ON DELETE SET NULL,    -- renew / line: the line
    package_id   INT    REFERENCES packages(id) ON DELETE SET NULL,
    pack_id      INT    REFERENCES credit_packs(id) ON DELETE SET NULL,
    description  TEXT   NOT NULL,
    credits      INT    NOT NULL DEFAULT 0,
    days         INT    NOT NULL DEFAULT 0,
    amount_cents INT    NOT NULL CHECK (amount_cents > 0),
    currency     TEXT   NOT NULL,
    email        TEXT   NOT NULL DEFAULT '',
    line_kind    TEXT   NOT NULL DEFAULT 'line',          -- shop: line | mag
    mac          TEXT   NOT NULL DEFAULT '',              -- shop: MAG box
    ip           TEXT   NOT NULL DEFAULT '',
    invoice_id   TEXT   NOT NULL DEFAULT '',
    invoice_status TEXT NOT NULL DEFAULT '',             -- last BTCPay status (New, Processing …)
    checkout_url TEXT   NOT NULL DEFAULT '',
    error        TEXT   NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    paid_at      TIMESTAMPTZ,
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX orders_pending ON orders (created_at) WHERE status = 'pending';
CREATE INDEX orders_invoice ON orders (invoice_id);
CREATE INDEX orders_account ON orders (account_id);
CREATE INDEX orders_user ON orders (user_id);

-- BTCPay Server connection (one row). The API key and webhook secret are
-- sealed with the panel's secret key.
CREATE TABLE billing_config (
    id                 INT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    server_url         TEXT    NOT NULL DEFAULT '',
    store_id           TEXT    NOT NULL DEFAULT '',
    api_key_enc        TEXT    NOT NULL DEFAULT '',
    webhook_id         TEXT    NOT NULL DEFAULT '',
    webhook_secret_enc TEXT    NOT NULL DEFAULT '',
    currency           TEXT    NOT NULL DEFAULT 'EUR',
    credits_enabled    BOOLEAN NOT NULL DEFAULT false,   -- resellers buy credits
    renew_enabled      BOOLEAN NOT NULL DEFAULT false,   -- customers renew their line
    shop_enabled       BOOLEAN NOT NULL DEFAULT false,   -- new customers buy a line
    shop_info          TEXT    NOT NULL DEFAULT '',      -- text on the shop page (terms, contact)
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO billing_config (id) VALUES (1);

-- The device code of a MAG box stays after activation: the customer signs in
-- to the customer area with MAC + code. Boxes bound before get a code.
UPDATE stb_devices SET activation_code = lpad((floor(random() * 1000000))::int::text, 6, '0')
WHERE activation_code = '';
