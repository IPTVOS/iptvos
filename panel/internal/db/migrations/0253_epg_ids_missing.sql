-- Guide ids a source had until lately, with the number of whole imports that
-- came without them. A channel keeps such an id: the automatic matching looks
-- for another guide only once the id is missing for days and several imports.
CREATE TABLE IF NOT EXISTS epg_ids_missing (
    source_id  INT  NOT NULL REFERENCES epg_sources (id) ON DELETE CASCADE,
    channel_id TEXT NOT NULL,
    since      TIMESTAMPTZ NOT NULL DEFAULT now(),
    imports    INT NOT NULL DEFAULT 0,
    PRIMARY KEY (source_id, channel_id)
);
