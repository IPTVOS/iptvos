-- The calendar of the wanted list: whether a series is still running (TMDB's
-- status), a movie's release date and when the title was last refreshed from
-- TMDB, so running series are refreshed daily – also once everything is there –
-- and new episodes are found when they are announced.
ALTER TABLE wanted ADD COLUMN tv_status TEXT NOT NULL DEFAULT '';
ALTER TABLE wanted ADD COLUMN release_date DATE;
ALTER TABLE wanted ADD COLUMN refreshed_at TIMESTAMPTZ;
CREATE INDEX wanted_episodes_air_idx ON wanted_episodes (air_date);
