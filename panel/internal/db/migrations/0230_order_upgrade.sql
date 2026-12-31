-- A renewal in the shop with a bigger package also pays its difference for
-- the time the line still has (owner, 31 Dec 2026). upgrade_cents: that part
-- of the order's price, upgrade_credits: that part of the credits a reseller
-- is charged. priced_at, priced_line: when it was worked out and what the line
-- was like then (store.lineState), so a line that changed before the money
-- came is noticed when the order is delivered. priced_terms: the prices of the
-- line's package and the ordered one at that moment (store.PricedTerms), the
-- order is settled with them. coupon_percent: the coupon was a share of the
-- price, so of the difference too (a fixed one is not).
-- delivery_note: what the seller should know about a delivered order (codes,
-- comma separated: first_only, more_time, too_much:<cents>, never_expires,
-- line_off).
ALTER TABLE orders ADD COLUMN IF NOT EXISTS upgrade_cents INT NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS upgrade_credits BIGINT NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS priced_at TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS priced_line TEXT NOT NULL DEFAULT '';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS priced_terms JSONB NOT NULL DEFAULT '{}';
ALTER TABLE orders ADD COLUMN IF NOT EXISTS coupon_percent BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_note TEXT NOT NULL DEFAULT '';
-- the unpaid manual orders the panel closes after 7 days
CREATE INDEX IF NOT EXISTS orders_manual_pending ON orders (created_at) WHERE status = 'pending' AND method = 'manual';
