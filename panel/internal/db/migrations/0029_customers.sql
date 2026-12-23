-- Customer accounts: end customers sign up with e-mail and password, buy
-- lines in the shop and manage all their lines in the customer area. They are
-- not panel accounts (admins): they can never reach the panel API.
CREATE TABLE customers (
    id             BIGSERIAL PRIMARY KEY,
    email          TEXT    NOT NULL,
    name           TEXT    NOT NULL DEFAULT '',
    password_hash  TEXT    NOT NULL,
    lang           TEXT    NOT NULL DEFAULT '',
    status         TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'disabled')),
    email_verified BOOLEAN NOT NULL DEFAULT false,
    notes          TEXT    NOT NULL DEFAULT '',
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at  TIMESTAMPTZ
);
CREATE UNIQUE INDEX customers_email ON customers (lower(email));

-- A line can belong to a customer account (bought in the shop or added by
-- the customer with its login).
ALTER TABLE users ADD COLUMN customer_id BIGINT REFERENCES customers(id) ON DELETE SET NULL;
CREATE INDEX users_customer ON users (customer_id);

ALTER TABLE orders ADD COLUMN customer_id BIGINT REFERENCES customers(id) ON DELETE SET NULL;
CREATE INDEX orders_customer ON orders (customer_id);

-- New customers may sign up in the customer area.
ALTER TABLE billing_config ADD COLUMN signup_enabled BOOLEAN NOT NULL DEFAULT true;
