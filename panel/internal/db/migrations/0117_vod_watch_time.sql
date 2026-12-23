-- Viewing statistics of movies and series like channels: watch minutes and
-- the peak of viewers at once per title and day (from the VOD viewer sessions
-- the load balancers report), next to the plays.
ALTER TABLE stat_vod ADD COLUMN IF NOT EXISTS minutes INT NOT NULL DEFAULT 0;
ALTER TABLE stat_vod ADD COLUMN IF NOT EXISTS peak INT NOT NULL DEFAULT 0;
