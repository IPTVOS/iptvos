-- Credits are sold down the reseller tree: the operator sells to super
-- resellers (and resellers without one), a super reseller to its resellers,
-- a reseller to its sub-resellers. Every seller sets its own credit packs
-- (its prices) and takes the money in its own BTCPay store and/or by manual
-- payment. The credits move from the seller's balance to the buyer.

-- The payment setup of a reseller account (the operator's stays in billing_config).
CREATE TABLE seller_billing (
    account_id         BIGINT PRIMARY KEY REFERENCES admins(id) ON DELETE CASCADE,
    server_url         TEXT    NOT NULL DEFAULT '',
    store_id           TEXT    NOT NULL DEFAULT '',
    api_key_enc        TEXT    NOT NULL DEFAULT '',
    webhook_id         TEXT    NOT NULL DEFAULT '',
    webhook_secret_enc TEXT    NOT NULL DEFAULT '',
    currency           TEXT    NOT NULL DEFAULT 'EUR',
    credits_enabled    BOOLEAN NOT NULL DEFAULT false,
    manual_enabled     BOOLEAN NOT NULL DEFAULT false,
    manual_info        TEXT    NOT NULL DEFAULT '',
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Credit packs of a reseller account for the accounts below it (NULL = the operator's).
ALTER TABLE credit_packs ADD COLUMN owner_id BIGINT REFERENCES admins(id) ON DELETE CASCADE;
CREATE INDEX credit_packs_owner ON credit_packs (owner_id);

-- Who sells: NULL = the operator. by_seller stays true when the seller
-- account is deleted later, so such an order is never taken for the operator's.
ALTER TABLE orders ADD COLUMN seller_id BIGINT REFERENCES admins(id) ON DELETE SET NULL;
ALTER TABLE orders ADD COLUMN by_seller BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX orders_seller ON orders (seller_id) WHERE seller_id IS NOT NULL;
