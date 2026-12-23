-- Scheduled automatic restarts of live channels (admin.RunRestartScheduler):
-- {"mode":"off"|"interval"|"daily"|"weekly","every_hours":12,"time":"21:00","days":[1,...,7]}
-- (days: ISO weekday, 1 = Monday). restart_last_at: the last automatic restart.
ALTER TABLE streams
    ADD COLUMN restart_schedule JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN restart_last_at  TIMESTAMPTZ;
