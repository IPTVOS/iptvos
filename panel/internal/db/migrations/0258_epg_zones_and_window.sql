-- A guide may name time zones the panel knows (zone_name) and ones it does
-- not, side by side: the times of the latter are read as UTC, and the source
-- says so. zone_unknown is the first of them; it replaces zone_known.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS zone_unknown TEXT NOT NULL DEFAULT '';
UPDATE epg_sources SET zone_unknown = zone_name, zone_name = '' WHERE NOT zone_known;
ALTER TABLE epg_sources DROP COLUMN zone_known;

-- The offsets of 0254 (offset_check) may also have been set on the channels
-- instead of on the source: channels_check marks the sources whose channels
-- had one before 2.0.4, until the operator saves the source.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS channels_check BOOLEAN NOT NULL DEFAULT false;
UPDATE epg_sources s SET channels_check = true WHERE EXISTS (SELECT 1 FROM streams t
    JOIN epg_channels c ON c.channel_id = t.epg_channel_id AND c.source_id = s.id WHERE t.epg_offset <> 0);

-- No programme ends after the 8 days a guide is kept for: one until 2099, as
-- fillers have, made every guide look as if it never ran out.
UPDATE epg_programmes SET stop = GREATEST(now() + interval '8 days', start + interval '30 minutes') WHERE stop > now() + interval '8 days';
UPDATE epg_sources SET guide_until = now() + interval '8 days' WHERE guide_until > now() + interval '8 days';
