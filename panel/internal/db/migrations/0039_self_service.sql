-- Customer self service: one free trial per customer account (package set in
-- the payment setup; NULL = no trials).
ALTER TABLE billing_config ADD COLUMN trial_package_id INT REFERENCES packages(id) ON DELETE SET NULL;
ALTER TABLE customers ADD COLUMN trial_at TIMESTAMPTZ;
