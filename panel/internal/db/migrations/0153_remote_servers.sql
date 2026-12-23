-- A remote library delivered through the load balancers (#516): remote_mode
-- 'servers' – the player gets a short-lived link to a load balancer, which
-- fetches the URL and passes the bytes on (node /rv), like a file on its own
-- disk. Without a healthy load balancer it falls back to the relay.
ALTER TABLE vod_libraries DROP CONSTRAINT vod_libraries_remote_mode_check;
ALTER TABLE vod_libraries ADD CONSTRAINT vod_libraries_remote_mode_check CHECK (remote_mode IN ('direct', 'relay', 'servers'));
