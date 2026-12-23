-- Credits with one decimal place (the owner's decision of 19 Dec 2026: "at
-- least 0.1 credit"). Every credit amount is stored in tenths of a credit in
-- a BIGINT (internal/credit): 2.5 credits = 25. Integers, not NUMERIC, keep
-- the double-entry ledger exact and simple (a transaction still adds up to
-- zero; SQL sums and comparisons work as before) and let the Go code count in
-- int64. Existing values become ten times larger, so nobody's balance,
-- price or ledger row changes in credits.
--
-- The ledger's hash chain (0047) covers delta and balance as text. The row
-- digest now prints them in credits (trim_scale(tenths / 10): 50 → "5",
-- 25 → "2.5"), so an old row, multiplied by ten here, hashes exactly as it did:
-- no row is re-chained, and credit_ledger_verify() must give the same answer
-- after the change as before it (checked below; otherwise nothing changes).
-- The column type change rewrites the table without firing its row triggers.

DO $$
DECLARE
    before BIGINT := credit_ledger_verify();
    after BIGINT;
BEGIN
    ALTER TABLE credit_log ALTER COLUMN delta TYPE BIGINT USING delta::bigint * 10,
                           ALTER COLUMN balance TYPE BIGINT USING balance::bigint * 10;

    CREATE OR REPLACE FUNCTION credit_row_digest(prev TEXT, r credit_log) RETURNS TEXT LANGUAGE sql IMMUTABLE AS $f$
        SELECT encode(sha256(convert_to(format('%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s',
            prev, r.id, r.tx_id, r.account_id, r.system, trim_scale(r.delta::numeric / 10), trim_scale(r.balance::numeric / 10),
            r.reason, r.note, r.actor_id, r.line_id, r.order_id, r.value_cents, r.counterparty_id, r.refund_of,
            to_char(r.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US')), 'UTF8')), 'hex')
    $f$;

    after := credit_ledger_verify();
    IF after IS DISTINCT FROM before THEN
        RAISE EXCEPTION 'credits in tenths: the ledger chain check changed from % to %', before, after;
    END IF;
END $$;

ALTER TABLE admins DROP CONSTRAINT IF EXISTS admins_credits_check,
                   DROP CONSTRAINT IF EXISTS admins_credits_low_at_check;
ALTER TABLE admins ALTER COLUMN credits TYPE BIGINT USING credits::bigint * 10,
                   ALTER COLUMN credits_low_at TYPE BIGINT USING credits_low_at::bigint * 10;
ALTER TABLE admins ADD CONSTRAINT admins_credits_check CHECK (credits >= 0),
                   ADD CONSTRAINT admins_credits_low_at_check CHECK (credits_low_at >= 0);

ALTER TABLE packages DROP CONSTRAINT IF EXISTS packages_credits_check;
ALTER TABLE packages ALTER COLUMN credits TYPE BIGINT USING credits::bigint * 10;
ALTER TABLE packages ADD CONSTRAINT packages_credits_check CHECK (credits >= 0);

ALTER TABLE reseller_prices DROP CONSTRAINT IF EXISTS reseller_prices_credits_check;
ALTER TABLE reseller_prices ALTER COLUMN credits TYPE BIGINT USING credits::bigint * 10;
-- a price set for an account below is at least 0.1 credit; a 0 saved before
-- becomes the smallest price (it gave lines away for nothing)
UPDATE reseller_prices SET credits = 1 WHERE credits = 0;
ALTER TABLE reseller_prices ADD CONSTRAINT reseller_prices_credits_check CHECK (credits BETWEEN 1 AND 10000000);

ALTER TABLE credit_packs DROP CONSTRAINT IF EXISTS credit_packs_credits_check;
ALTER TABLE credit_packs ALTER COLUMN credits TYPE BIGINT USING credits::bigint * 10;
ALTER TABLE credit_packs ADD CONSTRAINT credit_packs_credits_check CHECK (credits > 0);

ALTER TABLE orders ALTER COLUMN credits TYPE BIGINT USING credits::bigint * 10;

ALTER TABLE unlimited_plans DROP CONSTRAINT IF EXISTS unlimited_plans_extra_sub_credits_check,
                            DROP CONSTRAINT IF EXISTS unlimited_plans_monthly_credits_check;
ALTER TABLE unlimited_plans ALTER COLUMN extra_sub_credits TYPE BIGINT USING extra_sub_credits::bigint * 10,
                            ALTER COLUMN monthly_credits TYPE BIGINT USING monthly_credits::bigint * 10;
ALTER TABLE unlimited_plans ADD CONSTRAINT unlimited_plans_extra_sub_credits_check CHECK (extra_sub_credits >= 0),
                            ADD CONSTRAINT unlimited_plans_monthly_credits_check CHECK (monthly_credits > 0);
