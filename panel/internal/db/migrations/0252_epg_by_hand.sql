-- The guide channel was chosen in the panel (the channel editor, the API),
-- not taken from a playlist or matched by name: the automatic matching never
-- changes it. Channels from before this column count as not chosen by hand;
-- their id is only replaced when no source of the panel has it.
ALTER TABLE streams ADD COLUMN IF NOT EXISTS epg_by_hand BOOLEAN NOT NULL DEFAULT false;
