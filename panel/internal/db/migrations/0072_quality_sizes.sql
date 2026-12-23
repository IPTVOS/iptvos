-- Quality profiles limit the size like Radarr / Sonarr: megabytes per minute of
-- runtime (minimum, preferred, maximum) instead of a fixed size per file, so a
-- 90-minute film and a 3-hour film are judged alike and a season pack by the
-- runtime of its episodes. 0 = no limit (preferred 0 = no preference).
ALTER TABLE quality_profiles
    ADD COLUMN min_mb_min       NUMERIC(7,1) NOT NULL DEFAULT 0,
    ADD COLUMN preferred_mb_min NUMERIC(7,1) NOT NULL DEFAULT 0,
    ADD COLUMN max_mb_min       NUMERIC(7,1) NOT NULL DEFAULT 0;

-- Own profiles keep their limits, converted for a 110-minute film.
UPDATE quality_profiles SET
    min_mb_min = round(min_size_mb / 110.0, 1),
    max_mb_min = round(max_size_gb * 1024 / 110.0, 1);

ALTER TABLE quality_profiles DROP COLUMN min_size_mb, DROP COLUMN max_size_gb;

-- Runtime from TMDB (minutes; 0 = unknown, then 110 for a film and 45 for an episode).
ALTER TABLE wanted ADD COLUMN runtime INT NOT NULL DEFAULT 0;
ALTER TABLE wanted_episodes ADD COLUMN runtime INT NOT NULL DEFAULT 0;
UPDATE wanted w SET runtime = i.runtime FROM vod_items i
 WHERE w.kind = 'movie' AND i.library_id = w.library_id AND i.tmdb_id = w.tmdb_id AND i.runtime > 0;

-- Default profiles: English and German in 720p, 1080p and 4K.
UPDATE quality_profiles SET name = 'German 1080p' WHERE name = 'Deutsch 1080p'
   AND NOT EXISTS (SELECT 1 FROM quality_profiles WHERE name = 'German 1080p');
UPDATE quality_profiles SET name = 'German 4K' WHERE name = 'Deutsch 4K'
   AND NOT EXISTS (SELECT 1 FROM quality_profiles WHERE name = 'German 4K');

INSERT INTO quality_profiles (name, min_resolution, max_resolution, cutoff, require_words, prefer_words, reject_words) VALUES
 ('English 720p',  720,  720,  720,  '{}', '{bluray,web-dl,webdl,amzn,nf}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,german,french,ita,spanish,turkish}'),
 ('English 1080p', 720,  1080, 1080, '{}', '{bluray,web-dl,webdl,amzn,nf}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,german,french,ita,spanish,turkish}'),
 ('English 4K',    1080, 2160, 2160, '{}', '{hdr,dv,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,german,french,ita,spanish,turkish}'),
 ('German 720p',   720,  720,  720,  '{german,deutsch,ger,dl,multi}', '{dl,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,md,ld}'),
 ('German 1080p',  720,  1080, 1080, '{german,deutsch,ger,dl,multi}', '{dl,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,md,ld}'),
 ('German 4K',     1080, 2160, 2160, '{german,deutsch,ger,dl,multi}', '{dl,hdr,dv,bluray,web-dl,webdl}', '{cam,camrip,ts,telesync,hdcam,hdts,screener,scr,md,ld}')
ON CONFLICT (name) DO NOTHING;

-- Size limits of the default profiles (MB per minute): small enough to stream
-- well, without remux-sized files. 2-hour film: 720p 0.6–4.7 GB (preferred
-- 1.8 GB), 1080p 1.2–14 GB (4.1 GB), 4K 2.9–41 GB (10.5 GB).
UPDATE quality_profiles SET min_mb_min = 5,  preferred_mb_min = 15, max_mb_min = 40  WHERE name IN ('English 720p', 'German 720p');
UPDATE quality_profiles SET min_mb_min = 10, preferred_mb_min = 35, max_mb_min = 120 WHERE name IN ('English 1080p', 'German 1080p');
UPDATE quality_profiles SET min_mb_min = 25, preferred_mb_min = 90, max_mb_min = 350 WHERE name IN ('English 4K', 'German 4K');
