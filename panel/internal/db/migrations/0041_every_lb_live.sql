-- Every load balancer does VOD, live and catch-up: whether it can stream live
-- is reported by its agent (nodes.info->live), not configured. stream_url
-- stays as an optional override of the address players use.
ALTER TABLE nodes DROP COLUMN live;
