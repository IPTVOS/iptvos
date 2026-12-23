-- Indexer usage per UTC day: searches sent, searches that found at least one
-- usable release (hits) and releases grabbed. Shown in the indexer list and,
-- for the vendor's pool indexers, reported to the vendor to compare providers.
CREATE TABLE IF NOT EXISTS indexer_usage (
    day        DATE NOT NULL,
    indexer_id INT NOT NULL REFERENCES indexers ON DELETE CASCADE,
    searches   INT NOT NULL DEFAULT 0,
    hits       INT NOT NULL DEFAULT 0,
    grabs      INT NOT NULL DEFAULT 0,
    PRIMARY KEY (day, indexer_id)
);
