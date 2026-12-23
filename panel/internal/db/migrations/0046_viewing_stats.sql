-- Viewing statistics: channel starts per day (next to viewer minutes and
-- peak), plays of movies and series per day, and restream suspects.
ALTER TABLE stat_channels ADD COLUMN starts INT NOT NULL DEFAULT 0;

CREATE TABLE stat_vod (
    day     DATE   NOT NULL,
    item_id BIGINT NOT NULL REFERENCES vod_items(id) ON DELETE CASCADE, -- the movie, or the series of an episode
    plays   INT    NOT NULL DEFAULT 0,
    PRIMARY KEY (day, item_id)
);
CREATE INDEX stat_vod_item ON stat_vod (item_id);

-- Lines that look like a restream (scored hourly; see package restream).
CREATE TABLE restream_suspects (
    user_id        BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    score          INT NOT NULL,
    reasons        JSONB NOT NULL DEFAULT '[]',
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    notified_score INT NOT NULL DEFAULT 0,      -- last score the team was told about
    ignored        BOOLEAN NOT NULL DEFAULT false -- marked as fine by the team
);
