-- A provider's playlist counted by kind (live channels, movies, series), next to the total.
-- Filled at each playlist download (every 6 hours in the background, or Reload); 0 until then.
ALTER TABLE providers
    ADD COLUMN IF NOT EXISTS entry_live   INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS entry_movies INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS entry_series INT NOT NULL DEFAULT 0;
