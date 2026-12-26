-- One selected receiving store per seller. Replaced connections stay available
-- to reconcile earlier orders. NULL seller means the operator.
CREATE TABLE pay11_connections (
    id TEXT PRIMARY KEY,
    seller_id BIGINT REFERENCES admins(id) ON DELETE CASCADE,
    origin TEXT NOT NULL,
    store_id TEXT NOT NULL,
    store_name TEXT NOT NULL,
    key_enc TEXT NOT NULL,
    hook_id TEXT NOT NULL DEFAULT '',
    hook_enc TEXT NOT NULL DEFAULT '',
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    selected BOOLEAN NOT NULL DEFAULT TRUE,
    revision BIGINT NOT NULL DEFAULT 1,
    CHECK (NOT enabled OR selected),
    UNIQUE (origin, store_id)
);
CREATE UNIQUE INDEX pay11_selected ON pay11_connections (COALESCE(seller_id, 0)) WHERE selected;
ALTER TABLE orders DROP CONSTRAINT orders_method_check,
    ADD CONSTRAINT orders_method_check CHECK (method IN ('btcpay','manual','free','11pay')),
    ADD COLUMN pay11_connection TEXT,
    ADD CHECK ((method='11pay') = (pay11_connection IS NOT NULL));
CREATE UNIQUE INDEX orders_pay11_invoice ON orders(pay11_connection, invoice_id)
    WHERE method='11pay' AND invoice_id <> '';
ALTER TABLE storefronts DROP CONSTRAINT storefronts_pay_methods_check,
    ADD CONSTRAINT storefronts_pay_methods_check CHECK (pay_methods <@ ARRAY['btcpay','manual','11pay']::TEXT[]);
