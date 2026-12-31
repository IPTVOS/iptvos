-- The day of the month an unlimited plan is due: a plan started on the 31st is
-- due on the last day of shorter months, then on the 31st again. NULL (plans of
-- before): set with the next payment, from the day the plan is paid until.
ALTER TABLE account_plans ADD COLUMN anchor_day SMALLINT CHECK (anchor_day BETWEEN 1 AND 31);
