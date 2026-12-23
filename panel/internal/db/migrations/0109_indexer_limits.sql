-- Daily limits of an indexer account at the provider (UTC day, 0 = no
-- limit): API calls (searches) and NZB downloads (grabs). Own indexers set
-- them in the indexer form, the vendor's pool indexers get them from the
-- pool sync. Searches and grabs stop for the day once indexer_usage reaches them.
ALTER TABLE indexers ADD COLUMN IF NOT EXISTS api_limit INT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS grab_limit INT NOT NULL DEFAULT 0;
