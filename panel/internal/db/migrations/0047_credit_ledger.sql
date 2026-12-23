-- Credits as an immutable double-entry ledger (credit_log becomes the ledger).
--
-- Every movement is a transaction (tx_id) of rows whose deltas add up to
-- zero: the account row and its counter row – another account (transfer,
-- grant to a sub-account) or a system account (issue = credits created by
-- the operator or a payment, consumption = spent on lines, refund = given
-- back, opening = balances carried over when the ledger started).
-- admins.credits stays as a cache of the account rows, written in the same
-- transaction; the daily check compares both.
--
-- Rows can never be changed or deleted (trigger, also no foreign keys that
-- would null them), names are kept as written, and every row carries the
-- hash of the previous row, so a change made directly in the database is
-- found by credit_ledger_verify().

-- No foreign keys: deleting an account or a line must not touch the ledger.
ALTER TABLE credit_log DROP CONSTRAINT IF EXISTS credit_log_account_id_fkey;
ALTER TABLE credit_log DROP CONSTRAINT IF EXISTS credit_log_actor_id_fkey;
ALTER TABLE credit_log DROP CONSTRAINT IF EXISTS credit_log_line_id_fkey;
ALTER TABLE credit_log ALTER COLUMN account_id DROP NOT NULL;

ALTER TABLE credit_log ADD COLUMN tx_id           BIGINT;
ALTER TABLE credit_log ADD COLUMN system          TEXT CHECK (system IN ('issue', 'consumption', 'refund', 'opening'));
ALTER TABLE credit_log ADD COLUMN counterparty_id BIGINT;   -- the other account of a transfer
ALTER TABLE credit_log ADD COLUMN order_id        BIGINT;   -- payment that created the credits
ALTER TABLE credit_log ADD COLUMN value_cents     BIGINT;   -- money paid for the credits (purchases, sales)
ALTER TABLE credit_log ADD COLUMN currency        TEXT NOT NULL DEFAULT '';
ALTER TABLE credit_log ADD COLUMN account_name    TEXT NOT NULL DEFAULT '';
ALTER TABLE credit_log ADD COLUMN actor_name      TEXT NOT NULL DEFAULT '';
ALTER TABLE credit_log ADD COLUMN line_name       TEXT NOT NULL DEFAULT '';
ALTER TABLE credit_log ADD COLUMN refund_of       BIGINT;   -- the charge row a refund gives back
ALTER TABLE credit_log ADD COLUMN prev_hash       TEXT NOT NULL DEFAULT '';
ALTER TABLE credit_log ADD COLUMN hash            TEXT NOT NULL DEFAULT '';
-- A row belongs to an account or to a system account, never both.
ALTER TABLE credit_log ADD CONSTRAINT credit_log_side CHECK (account_id IS NULL OR system IS NULL);
ALTER TABLE credit_log ADD CONSTRAINT credit_log_side_set CHECK (account_id IS NOT NULL OR system IS NOT NULL);
CREATE SEQUENCE credit_tx_seq;
CREATE INDEX credit_log_tx ON credit_log (tx_id);
CREATE INDEX credit_log_line ON credit_log (line_id, id DESC) WHERE line_id IS NOT NULL;
CREATE UNIQUE INDEX credit_log_refund_once ON credit_log (refund_of) WHERE refund_of IS NOT NULL AND account_id IS NOT NULL;

-- Names as they were (rows outlive accounts and lines).
UPDATE credit_log l SET account_name = a.username FROM admins a WHERE a.id = l.account_id;
UPDATE credit_log l SET actor_name = a.username FROM admins a WHERE a.id = l.actor_id;
UPDATE credit_log l SET line_name = u.username FROM users u WHERE u.id = l.line_id;
-- Old rows were single-entry (a transfer's other side was only in the
-- note): each becomes its own transaction with a counter row "opening".
UPDATE credit_log SET tx_id = nextval('credit_tx_seq') WHERE tx_id IS NULL;
INSERT INTO credit_log (tx_id, system, delta, balance, reason, note, created_at)
SELECT tx_id, 'opening', -delta, 0, reason, 'Before the ledger', created_at FROM credit_log WHERE account_id IS NOT NULL ORDER BY id;

-- Opening balance where the cache and the old rows disagree (the old log
-- could be pruned by the retention): one transaction per account.
WITH diff AS (
    SELECT a.id, a.username, a.credits, a.credits - COALESCE(s.sum, 0) AS delta, nextval('credit_tx_seq') AS tx
      FROM admins a LEFT JOIN (SELECT account_id, sum(delta) AS sum FROM credit_log GROUP BY account_id) s ON s.account_id = a.id
     WHERE a.credits <> COALESCE(s.sum, 0)
), acc AS (
    INSERT INTO credit_log (tx_id, account_id, account_name, delta, balance, reason, note)
    SELECT tx, id, username, delta, credits, 'opening', 'Balance carried over' FROM diff
)
INSERT INTO credit_log (tx_id, system, delta, balance, reason, note)
SELECT tx, 'opening', -delta, 0, 'opening', 'Balance carried over' FROM diff;

-- ---- hash chain ---------------------------------------------------------------

CREATE TABLE credit_chain (
    one       BOOLEAN PRIMARY KEY DEFAULT true CHECK (one),
    last_id   BIGINT NOT NULL DEFAULT 0,
    last_hash TEXT   NOT NULL DEFAULT ''
);
INSERT INTO credit_chain DEFAULT VALUES;

-- The hashed content of a row (NULL prints as an empty field).
CREATE FUNCTION credit_row_digest(prev TEXT, r credit_log) RETURNS TEXT LANGUAGE sql IMMUTABLE AS $$
    SELECT encode(sha256(convert_to(format('%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s|%s',
        prev, r.id, r.tx_id, r.account_id, r.system, r.delta, r.balance, r.reason, r.note,
        r.actor_id, r.line_id, r.order_id, r.value_cents, r.counterparty_id, r.refund_of,
        to_char(r.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US')), 'UTF8')), 'hex')
$$;

-- Existing rows get their chain once, in id order.
DO $$
DECLARE
    r credit_log;
    prev TEXT := '';
    h TEXT;
BEGIN
    FOR r IN SELECT * FROM credit_log ORDER BY id LOOP
        h := credit_row_digest(prev, r);
        UPDATE credit_log SET prev_hash = prev, hash = h WHERE id = r.id;
        prev := h;
    END LOOP;
    UPDATE credit_chain SET last_id = COALESCE((SELECT max(id) FROM credit_log), 0), last_hash = prev;
END $$;

-- New rows: the chain row is locked, so rows are numbered and chained one
-- after another (the id is taken under the lock: id order = chain order).
CREATE FUNCTION credit_log_chain() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    prev TEXT;
BEGIN
    SELECT last_hash INTO prev FROM credit_chain FOR UPDATE;
    NEW.id := nextval(pg_get_serial_sequence('credit_log', 'id'));
    NEW.created_at := COALESCE(NEW.created_at, now());
    NEW.prev_hash := prev;
    NEW.hash := credit_row_digest(prev, NEW);
    UPDATE credit_chain SET last_id = NEW.id, last_hash = NEW.hash;
    RETURN NEW;
END $$;
CREATE TRIGGER credit_log_chain BEFORE INSERT ON credit_log FOR EACH ROW EXECUTE FUNCTION credit_log_chain();

-- Immutable from here on.
CREATE FUNCTION credit_log_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'credit ledger rows cannot be changed or deleted';
END $$;
CREATE TRIGGER credit_log_no_update BEFORE UPDATE OR DELETE ON credit_log FOR EACH ROW EXECUTE FUNCTION credit_log_immutable();
CREATE TRIGGER credit_log_no_truncate BEFORE TRUNCATE ON credit_log FOR EACH STATEMENT EXECUTE FUNCTION credit_log_immutable();

-- Check: the first row whose hash does not match (NULL = the chain is intact).
CREATE FUNCTION credit_ledger_verify() RETURNS BIGINT LANGUAGE plpgsql STABLE AS $$
DECLARE
    r credit_log;
    prev TEXT := '';
BEGIN
    FOR r IN SELECT * FROM credit_log ORDER BY id LOOP
        IF r.prev_hash <> prev OR r.hash <> credit_row_digest(prev, r) THEN
            RETURN r.id;
        END IF;
        prev := r.hash;
    END LOOP;
    IF prev <> (SELECT last_hash FROM credit_chain) THEN
        RETURN -1;  -- rows at the end were removed
    END IF;
    RETURN NULL;
END $$;

-- The credit history is kept forever now.
DELETE FROM settings WHERE key = 'retain_credits_days';

-- Money actually paid for an order (BTCPay over- and partial payments).
ALTER TABLE orders ADD COLUMN paid_cents BIGINT;

