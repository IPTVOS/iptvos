-- TMDB scans started by hand (#516): Movies / Series › "Fetch missing" and
-- "Fetch all", a bulk "Refresh metadata" and the optional periodic refresh
-- queue titles with metadata_queued, so their progress can be shown and the
-- queue stopped. New titles (metadata_at NULL, not queued) go first.
ALTER TABLE vod_items ADD COLUMN metadata_queued BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX vod_items_metadata_queued_idx ON vod_items (kind) WHERE metadata_queued;
