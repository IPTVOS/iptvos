-- Names such as "Paper Lantern (2010) 4K" were stored as "Paper Lantern (":
-- only titles whose key shows the year behind that bracket, or that came from
-- a playlist film. A title TMDB did not know under that name is asked for again.
UPDATE vod_items SET title = rtrim(title, ' -._|:(['),
       metadata_at = CASE WHEN tmdb_id IS NULL AND metadata_error <> '' THEN NULL ELSE metadata_at END,
       metadata_error = CASE WHEN tmdb_id IS NULL THEN '' ELSE metadata_error END
 WHERE title LIKE '%(' AND year IS NOT NULL AND rtrim(title, ' -._|:([') <> ''
   AND (folder LIKE 'stream:%' OR position('(' || year || ')' IN folder) > 0);

-- The key a playlist's series is found by, also where TMDB has renamed the
-- title since. One whose right key another title has keeps its own.
UPDATE vod_items i SET folder = x.folder
  FROM (SELECT i.id, i.library_id, rtrim(m[1], ' -._|:([') || ' (' || m[2] || ')' || COALESCE(m[3], '') AS folder
          FROM vod_items i JOIN vod_libraries l ON l.id = i.library_id AND l.source = 'remote',
               regexp_match(i.folder, '^(.*\S) ?\( \((\d{4})\)( \{[a-z]{2}\})?$') m
         WHERE rtrim(m[1], ' -._|:([') <> '') x
 WHERE i.id = x.id
   AND NOT EXISTS (SELECT 1 FROM vod_items o WHERE o.library_id = x.library_id AND o.folder = x.folder AND o.id <> x.id);
