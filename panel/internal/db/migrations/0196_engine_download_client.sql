-- A download client installed on a stream server by the panel (#113): the
-- operator's choice ("Install a download client" when adding or updating a
-- load balancer over SSH). The client registers itself through the agent's
-- report (download_clients, url agent://<server id>, managed).
ALTER TABLE engine_servers ADD COLUMN download_client BOOLEAN NOT NULL DEFAULT false;
