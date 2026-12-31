-- A channel's outage from its alarm until it plays again: one alarm and one
-- all-clear each, also over a restart of the panel. Channels that are down
-- now start without one: their next failure raises the alarm.
ALTER TABLE stream_health ADD COLUMN IF NOT EXISTS down_since TIMESTAMPTZ;
