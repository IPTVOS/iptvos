-- A renewal in the shop with a bigger package also pays its difference for
-- the time the line still has (owner, 31 Dec 2026). upgrade_cents: that part
-- of the order's price; priced_until: the expiry it was worked out for, so a
-- line that got more time before the money came is noticed.
-- delivery_note: what the seller should know about a delivered order (codes,
-- comma separated: first_only, more_time, never_expires, line_off).
ALTER TABLE orders ADD COLUMN IF NOT EXISTS upgrade_cents INT NOT NULL DEFAULT 0;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS priced_until TIMESTAMPTZ;
ALTER TABLE orders ADD COLUMN IF NOT EXISTS delivery_note TEXT NOT NULL DEFAULT '';
-- the unpaid manual orders the panel closes after 7 days
CREATE INDEX IF NOT EXISTS orders_manual_pending ON orders (created_at) WHERE status = 'pending' AND method = 'manual';
