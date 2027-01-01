-- Fixed times of 24/7 channels (internal/engine/timetable): a title's time of
-- day ("20:15", '': none) and days of the week (bit 0: Monday, 0: every day),
-- in the time zone the list was saved with.
ALTER TABLE playout_items ADD COLUMN at_time TEXT NOT NULL DEFAULT '', ADD COLUMN days SMALLINT NOT NULL DEFAULT 0;
ALTER TABLE playout_channels ADD COLUMN zone TEXT NOT NULL DEFAULT '';
