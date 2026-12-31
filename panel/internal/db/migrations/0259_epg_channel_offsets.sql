-- The offsets of 0254 (offset_check) may also have been set on the channels
-- instead of on the source: channels_check marks the sources whose channels
-- had one before 2.0.4, until the operator saves the source.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS channels_check BOOLEAN NOT NULL DEFAULT false;
UPDATE epg_sources s SET channels_check = true WHERE EXISTS (SELECT 1 FROM streams t
    JOIN epg_channels c ON c.channel_id = t.epg_channel_id AND c.source_id = s.id WHERE t.epg_offset <> 0);
