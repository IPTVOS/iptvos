-- Test lines: trial packages can run for hours, resellers get a daily quota
-- and a cap on running test lines (defaults in the settings, per account
-- here), and a converted test line is remembered for the conversion rate.
ALTER TABLE packages ADD COLUMN trial_hours INT CHECK (trial_hours BETWEEN 1 AND 720);
ALTER TABLE users ADD COLUMN trial_converted_at TIMESTAMPTZ;

CREATE TABLE account_trials (
    admin_id   BIGINT PRIMARY KEY REFERENCES admins (id) ON DELETE CASCADE,
    enabled    BOOLEAN NOT NULL DEFAULT true,
    per_day    INT CHECK (per_day BETWEEN 0 AND 1000),     -- NULL = the default of the settings
    max_active INT CHECK (max_active BETWEEN 0 AND 10000)  -- NULL = the default (0 = no cap)
);
