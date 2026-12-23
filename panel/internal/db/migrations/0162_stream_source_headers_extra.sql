-- More request headers for a channel's sources ({"Cookie": "…", "X-Name": "…"}),
-- sent by the 2.0 stream servers to the sources on the main source's host (next to source_user_agent
-- and source_referer). The XUI importer fills it from a stream's cookie and
-- headers options.
ALTER TABLE streams ADD COLUMN source_headers JSONB NOT NULL DEFAULT '{}'::jsonb;
