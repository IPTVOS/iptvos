-- XXX content (a module the vendor switches on per panel; alpha): a library
-- whose titles count as adult for every line – age lock, hide mode – and that
-- stays out of TMDB, requests and suggestions.
ALTER TABLE vod_libraries ADD COLUMN IF NOT EXISTS adult BOOLEAN NOT NULL DEFAULT false;
