-- An episode stream moved into the series library (#516) keeps playing under
-- its old id too: the map names the episode, not only the series.
ALTER TABLE stream_moved ADD COLUMN episode_id BIGINT REFERENCES vod_episodes (id) ON DELETE CASCADE;
CREATE INDEX stream_moved_episode_idx ON stream_moved (episode_id) WHERE episode_id IS NOT NULL;
