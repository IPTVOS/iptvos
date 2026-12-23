-- Ledger ids are taken only by the chain trigger (under the chain lock), not
-- also by the column default: no gaps of two between bookings.
ALTER TABLE credit_log ALTER COLUMN id DROP DEFAULT;
