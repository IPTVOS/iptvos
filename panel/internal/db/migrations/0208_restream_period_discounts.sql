-- The discount per paid period of restream lines moves from the shop's
-- settings to each restream package (#178): every package takes the tiers
-- set until now ({"2": 5, "3": 10, "6": 15} = months -> percent).
ALTER TABLE restream_packages ADD COLUMN period_discounts JSONB NOT NULL DEFAULT '{}';
UPDATE restream_packages SET period_discounts = COALESCE((SELECT restream_discounts FROM billing_config WHERE id = 1), '{}');
ALTER TABLE billing_config DROP COLUMN restream_discounts;
