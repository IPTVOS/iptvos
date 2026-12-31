-- A channel's outage from its alarm until it plays again: one alarm and one
-- all-clear each, also over a restart of the panel. A channel whose incident
-- is open now is in one already and gets its all-clear; the others that are
-- down start without one: their next failure raises the alarm.
ALTER TABLE stream_health ADD COLUMN IF NOT EXISTS down_since TIMESTAMPTZ;
UPDATE stream_health h SET down_since = i.opened_at
  FROM ops_incidents i
 WHERE i.key = 'stream:' || h.stream_id AND i.state <> 'resolved' AND h.down_since IS NULL;
