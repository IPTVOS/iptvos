-- A channel stopped from the panel (Stop) stays stopped until Start or Restart: the servers drop its
-- always-on path, the source lookup refuses it (no viewer, preview or schedule starts it) and the
-- automatic restarts skip it. Before, Stop only ended the ingest once and an always-on channel came
-- back by itself a few seconds later. NULL: not stopped.
ALTER TABLE streams ADD COLUMN stopped_at timestamptz;
ALTER TABLE streams ADD COLUMN stopped_by bigint REFERENCES admins (id) ON DELETE SET NULL;
