-- The offer of a storefront (#178): every package it sells is sold for the
-- periods it picks – 1 to 12 months and 2 years –, each with its own price
-- (none = the package's price for its own term, scaled to the period).
-- periods: {"line": {"<package id>": {"<months>": {"EUR": 1299}}},
--           "restream": {"<restream package id>": {"<months>": {}}}}
-- A package without an entry is sold for its own term (line packages; "0"
-- = a term that is not whole months) or 1-6 months (restream), as before.
ALTER TABLE storefronts ADD COLUMN periods JSONB NOT NULL DEFAULT '{}';

-- A reseller's own price of a package becomes the price of the package's
-- own term (the months its days stand for, as the storefront pages count them).
UPDATE storefronts f SET periods = jsonb_build_object('line', COALESCE((
    SELECT jsonb_object_agg(pr.key, jsonb_build_object(
        (CASE WHEN p.duration_days BETWEEN 28 AND 31 THEN 1
              WHEN p.duration_days BETWEEN 360 AND 366 THEN 12
              WHEN p.duration_days BETWEEN 720 AND 732 THEN 24
              WHEN p.duration_days > 31 AND p.duration_days % 30 = 0 AND p.duration_days / 30 <= 36 THEN p.duration_days / 30
              ELSE 0 END)::text, pr.value))
      FROM jsonb_each(f.prices) pr JOIN packages p ON p.id::text = pr.key), '{}'::jsonb))
 WHERE f.prices <> '{}'::jsonb;
ALTER TABLE storefronts DROP COLUMN prices;

-- The free trial is set per storefront: the shop's trial package goes to
-- every storefront of the operator that used it (one without trials of its
-- own). Only a trial package can be a storefront's trial.
UPDATE storefronts f SET trial_package_ids = ARRAY[b.trial_package_id]
  FROM billing_config b JOIN packages p ON p.id = b.trial_package_id AND p.is_trial
 WHERE b.id = 1 AND f.owner_id IS NULL AND cardinality(f.trial_package_ids) = 0;
ALTER TABLE billing_config DROP COLUMN trial_package_id;

-- An order's period: up to 2 years (lines too, not only restream).
ALTER TABLE orders DROP CONSTRAINT IF EXISTS orders_months_check;
ALTER TABLE orders ADD CONSTRAINT orders_months_check CHECK (months BETWEEN 0 AND 24);
