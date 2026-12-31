-- The time zone a source's guide names, when it is not written as "+0200"
-- (epg.Parsed.Zone; zone_known false: the panel does not know it and reads
-- the times as UTC). Before 2.0.4 every such time was read as UTC, and a Time
-- offset may have been set against it: offset_check marks the offsets from
-- before, until the operator saves one again.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS zone_name TEXT NOT NULL DEFAULT '';
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS zone_known BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS offset_check BOOLEAN NOT NULL DEFAULT false;
UPDATE epg_sources SET offset_check = true WHERE time_offset <> 0;
