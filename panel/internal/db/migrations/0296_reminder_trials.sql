-- Renewal reminders for test lines: only those that run at least this many
-- hours get one (0 = every test line, -1 = none).
ALTER TABLE billing_config
    ADD COLUMN IF NOT EXISTS reminder_trial_hours INT NOT NULL DEFAULT 24 CHECK (reminder_trial_hours BETWEEN -1 AND 8760);
