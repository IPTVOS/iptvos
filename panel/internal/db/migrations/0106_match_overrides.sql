-- Files matched by hand (Libraries › unmatched files): the title (TMDB id)
-- and, for series, season and episode a file belongs to. Scans apply them
-- instead of what the file name says, so a match is never undone.
CREATE TABLE IF NOT EXISTS vod_match_overrides (
    root_id    INT NOT NULL REFERENCES vod_roots (id) ON DELETE CASCADE,
    rel_path   TEXT NOT NULL,
    tmdb_id    INT NOT NULL,
    season     INT NOT NULL DEFAULT -1,
    episode    INT NOT NULL DEFAULT -1,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (root_id, rel_path)
);
