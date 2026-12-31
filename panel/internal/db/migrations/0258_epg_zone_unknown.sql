-- A guide may name time zones the panel knows (zone_name) and ones it does
-- not, side by side: the times of the latter are read as UTC, and the source
-- says so. zone_unknown is the first of them; it replaces zone_known.
ALTER TABLE epg_sources ADD COLUMN IF NOT EXISTS zone_unknown TEXT NOT NULL DEFAULT '';
UPDATE epg_sources SET zone_unknown = zone_name, zone_name = '' WHERE NOT zone_known;
ALTER TABLE epg_sources DROP COLUMN zone_known;
