-- Reseller API v1 endpoints (IPT-364).

-- credits.low: when a line charge takes the account's balance below this
-- number, it gets the credits.low webhook and an e-mail (0 = off).
ALTER TABLE admins ADD COLUMN credits_low_at INT NOT NULL DEFAULT 0 CHECK (credits_low_at >= 0);
