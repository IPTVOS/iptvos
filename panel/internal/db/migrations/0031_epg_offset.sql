-- EPG time correction: a whole guide source (e.g. listings in the wrong time
-- zone) or one channel (a +1 / timeshift channel that uses the guide of the
-- original). Minutes, applied when the guide is read.
ALTER TABLE epg_sources ADD COLUMN time_offset INT NOT NULL DEFAULT 0 CHECK (time_offset BETWEEN -1440 AND 1440);
ALTER TABLE streams ADD COLUMN epg_offset INT NOT NULL DEFAULT 0 CHECK (epg_offset BETWEEN -1440 AND 1440);
