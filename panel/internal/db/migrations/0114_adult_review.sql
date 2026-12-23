-- Adult Content: what the block list refused in a folder (the scan does not
-- index these; the operator removes them), and scenes or movies named by hand.
CREATE TABLE IF NOT EXISTS adult_blocked_files (
    root_id  INT NOT NULL REFERENCES vod_roots (id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    word     TEXT NOT NULL DEFAULT '',
    size     BIGINT NOT NULL DEFAULT 0,
    seen_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (root_id, rel_path)
);
ALTER TABLE vod_match_overrides ADD COLUMN IF NOT EXISTS folder TEXT NOT NULL DEFAULT '';
ALTER TABLE vod_match_overrides ADD COLUMN IF NOT EXISTS year INT NOT NULL DEFAULT 0;
ALTER TABLE vod_match_overrides ADD COLUMN IF NOT EXISTS ep_title TEXT NOT NULL DEFAULT '';
ALTER TABLE vod_match_overrides ADD COLUMN IF NOT EXISTS ep_date DATE;
