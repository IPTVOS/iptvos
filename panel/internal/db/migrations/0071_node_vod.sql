-- A load balancer serves VOD (library folders, downloads, nzbfast) only when
-- chosen; live-only servers save the resources. Existing servers keep VOD
-- when they have library folders, are used by a library or a download client,
-- or were set up by hand (their folders are configured on the server itself).
ALTER TABLE nodes ADD COLUMN vod BOOLEAN NOT NULL DEFAULT false;
UPDATE nodes n SET vod = (n.roots <> '' OR NOT n.managed
    OR EXISTS (SELECT 1 FROM vod_roots r WHERE r.node_id = n.id)
    OR EXISTS (SELECT 1 FROM download_clients c WHERE c.node_id = n.id));

-- Download clients the panel set up itself (nzbfast on a VOD load balancer):
-- removed again when the server stops serving VOD.
ALTER TABLE download_clients ADD COLUMN managed BOOLEAN NOT NULL DEFAULT false;
