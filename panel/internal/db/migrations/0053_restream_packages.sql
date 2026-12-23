-- Restream packages: for customers who restream (relay channels to their own
-- servers). A restream line is like a customer line, but limited by
-- connections (one per channel relayed, all from the same server IPs), paid
-- per month – 1 to 6 months ahead, longer periods with a discount – and
-- excluded from the sharing and restream detection.

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_kind_check;
ALTER TABLE users ADD CONSTRAINT users_kind_check CHECK (kind IN ('line', 'mag', 'restream'));

-- A restream package: price_cents is the price of one month, max_connections the limit.
ALTER TABLE packages ADD COLUMN restream BOOLEAN NOT NULL DEFAULT false;

-- Restream offer: on/off and the discount per period (months -> percent;
-- a period uses the highest tier at or below it, e.g. 4 months -> the 3-month discount).
ALTER TABLE billing_config ADD COLUMN restream_enabled   BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE billing_config ADD COLUMN restream_discounts JSONB   NOT NULL DEFAULT '{"2": 5, "3": 10, "6": 15}';

-- Paid months of a restream order (0 = days, as before).
ALTER TABLE orders ADD COLUMN months INT NOT NULL DEFAULT 0 CHECK (months BETWEEN 0 AND 6);
