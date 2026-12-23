-- Optional conversion of a library's files to MP4 on the load balancer (like
-- XUI's target container): video copied, audio to AAC, so every player can
-- play and seek. off | keep (MP4 next to the original) | replace (original
-- deleted after a successful conversion).
ALTER TABLE vod_libraries ADD COLUMN convert TEXT NOT NULL DEFAULT 'off' CHECK (convert IN ('off', 'keep', 'replace'));
-- Why a file could not be converted ('' = not tried or fine); not retried.
ALTER TABLE vod_files ADD COLUMN convert_error TEXT NOT NULL DEFAULT '';
