-- No programme ends after the 8 days a guide is kept for: one until 2099, as
-- fillers have, made every guide look as if it never ran out.
UPDATE epg_programmes SET stop = GREATEST(now() + interval '8 days', start + interval '30 minutes') WHERE stop > now() + interval '8 days';
UPDATE epg_sources SET guide_until = now() + interval '8 days' WHERE guide_until > now() + interval '8 days';
