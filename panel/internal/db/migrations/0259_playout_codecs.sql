-- What is in the files of a custom channel is reported one by one. From
-- codecs_from on, a file known to have other codecs than the list is left out;
-- before, the list waits until all of its files are known, so that it changes
-- once. The panel sets it to now() when they are; a file that is never
-- reported holds it up for half an hour.
ALTER TABLE playout_channels ADD COLUMN IF NOT EXISTS codecs_from TIMESTAMPTZ NOT NULL DEFAULT now() + interval '30 minutes';
