-- Main is a stream server only when chosen (#188, the XUI model): the
-- "Main serves viewers" switch on Main's server card. A load balancer always
-- serves (the column is read for Main only). New installs start with it on
-- (a one-server install serves from Main; the first load balancer turns it
-- off when the operator agrees).
ALTER TABLE engine_servers ADD COLUMN serves_viewers BOOLEAN NOT NULL DEFAULT true;

-- Existing installs keep working: Main keeps serving where it is in use (no
-- active load balancer, a channel's server list or its timeshift or
-- thumbnail server names it, or a VOD file lives on it); otherwise the
-- channels without a list move to the load balancers.
UPDATE engine_servers m SET serves_viewers = false
WHERE m.role = 'main'
  AND EXISTS (SELECT 1 FROM engine_servers l WHERE l.role = 'lb' AND l.status = 'active')
  AND NOT EXISTS (SELECT 1 FROM engine_channel_servers cs WHERE cs.server_id = m.id)
  AND NOT EXISTS (SELECT 1 FROM engine_channels c WHERE c.timeshift_server = m.id OR c.thumbnail_server = m.id)
  AND NOT EXISTS (SELECT 1 FROM engine_vod_files f WHERE f.state NOT IN ('failed', 'deleted') AND (f.home_lb = m.id OR m.id = ANY (f.mirrors)));
