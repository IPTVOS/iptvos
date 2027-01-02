-- Add-on packages: extra bouquets ("Sports", "Kids") on a line that has a
-- package. An add-on is a row of packages (is_addon) so that it has what a
-- package has: bouquets, a price in credits, a price per
-- reseller account, the reseller right "packages". Its prices are for a month
-- (duration_days is 30 and not used); it is never a line's package.
-- fits_package_ids: the packages it can be added to (empty = every package).
ALTER TABLE packages
    ADD COLUMN is_addon         BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN fits_package_ids INT[]   NOT NULL DEFAULT '{}';

-- The add-ons of a line, apart from the line's own bouquets (user_bouquets):
-- nothing that sets or replaces a line's bouquets touches them.
-- ends_at: NULL = it ends with the line; a date = the line was renewed
-- without it and it runs out then. charge_ids: the ledger rows that paid for
-- it (credit_log.id), for the refund when it is taken off again.
CREATE TABLE line_addons (
    user_id    BIGINT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    addon_id   INT    NOT NULL REFERENCES packages (id) ON DELETE RESTRICT,
    added_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    ends_at    TIMESTAMPTZ,
    charge_ids BIGINT[] NOT NULL DEFAULT '{}',
    PRIMARY KEY (user_id, addon_id)
);
CREATE INDEX line_addons_addon ON line_addons (addon_id);

-- What a line may watch: its own bouquets and those of its add-ons. A line
-- without bouquets of its own sees every channel and keeps doing so: an
-- add-on alone never narrows it.
CREATE VIEW line_bouquets AS
SELECT ub.user_id, ub.bouquet_id, ub.position FROM user_bouquets ub
UNION ALL
SELECT DISTINCT la.user_id, pb.bouquet_id, NULL::int
  FROM line_addons la JOIN package_bouquets pb ON pb.package_id = la.addon_id
 WHERE (la.ends_at IS NULL OR la.ends_at > now())
   AND EXISTS (SELECT 1 FROM user_bouquets o WHERE o.user_id = la.user_id)
   AND NOT EXISTS (SELECT 1 FROM user_bouquets o WHERE o.user_id = la.user_id AND o.bouquet_id = pb.bouquet_id);

-- The shop sells add-ons for money: an order that puts add-ons on a line
-- (kind line_addons), and the add-ons of a line a renewal renews with it.
-- line_addons keeps what was agreed when the order was made – each add-on
-- with its name, days, amount, the selling reseller's credits and (kind
-- line_addons) the day it was priced to –, so that a later price or a changed
-- line does not alter a paid order. Not the restream add-on of an order
-- (addon_package_id): that is a second line.
ALTER TABLE orders DROP CONSTRAINT orders_kind_check;
ALTER TABLE orders ADD CONSTRAINT orders_kind_check CHECK (kind IN ('credits', 'renew', 'line', 'line_addons'));
ALTER TABLE orders ADD COLUMN line_addons JSONB NOT NULL DEFAULT '[]';
