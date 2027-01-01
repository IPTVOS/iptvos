-- Renewal reminders in several steps: after the first one (reminder_days) again
-- this many days before the expiry. What was sent is told by sent_at, so the
-- reminders sent so far count.
ALTER TABLE billing_config ADD COLUMN reminder_again INT[] NOT NULL DEFAULT '{}';
