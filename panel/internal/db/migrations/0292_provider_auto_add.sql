-- New channels and titles of a provider's playlist added every day, beside
-- those already imported from the same groups (off until it is turned on).
ALTER TABLE providers
    ADD COLUMN IF NOT EXISTS auto_add        BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS auto_add_limit  INT NOT NULL DEFAULT 200 CHECK (auto_add_limit BETWEEN 1 AND 10000),
    ADD COLUMN IF NOT EXISTS auto_add_result JSONB;
-- The entries that are not new any more: what was in the playlist when it was
-- turned on, was offered in an import or was seen by a run (8 bytes per hash).
-- An entry left out on purpose or deleted later does not come back. waiting:
-- the new entries of the last run a person has to answer.
CREATE TABLE IF NOT EXISTS provider_known_entries (
    provider_id BIGINT PRIMARY KEY REFERENCES providers (id) ON DELETE CASCADE,
    hashes      BYTEA NOT NULL,
    waiting     BYTEA NOT NULL DEFAULT '',
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
