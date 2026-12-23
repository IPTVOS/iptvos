-- Orders paid completely with a coupon cost nothing.
ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_amount_cents_check;
ALTER TABLE orders ADD CONSTRAINT orders_amount_cents_check CHECK (amount_cents >= 0);
