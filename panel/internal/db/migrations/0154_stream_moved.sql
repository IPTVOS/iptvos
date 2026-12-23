-- VOD streams moved into the library (#516, "Move to Movies"): a stream
-- becomes a remote title; its old id keeps playing (players kept
-- /movie/…/<stream id> links and favourites) through this map. A moved
-- title's file remembers the provider line it came from.
CREATE TABLE stream_moved (
    stream_id BIGINT PRIMARY KEY,
    item_id   BIGINT NOT NULL REFERENCES vod_items (id) ON DELETE CASCADE,
    moved_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX stream_moved_item_idx ON stream_moved (item_id);

ALTER TABLE vod_files ADD COLUMN provider_id BIGINT REFERENCES providers (id) ON DELETE SET NULL;
CREATE INDEX vod_files_provider_idx ON vod_files (provider_id) WHERE provider_id IS NOT NULL;
