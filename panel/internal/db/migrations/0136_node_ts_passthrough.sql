-- Live TS without RTSP (IPT-286): the ingest on this load balancer writes the
-- channel as MPEG-TS to the delivery's Unix socket as well, every stream
-- copied, and the delivery passes it through. Off until switched on.
ALTER TABLE nodes ADD COLUMN ts_passthrough BOOLEAN NOT NULL DEFAULT false;
