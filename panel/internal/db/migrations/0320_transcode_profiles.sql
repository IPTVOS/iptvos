-- The operator's own transcoding profiles, beside the built-in ones (1080p,
-- 720p, 480p). spec holds numbers and words of short lists only (checked by
-- store.TranscodeSpec): nothing of it becomes an argument of FFmpeg as text.
-- A channel names one in engine_options.transcode as 'p<id>'. logo is the
-- picture put on the converted one: a PNG the panel wrote itself from the
-- upload, at most 512 pixels a side.
CREATE TABLE transcode_profiles (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name       TEXT NOT NULL,
    spec       JSONB NOT NULL,
    logo       BYTEA,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX transcode_profiles_name ON transcode_profiles (lower(name));

-- What conversion may take of a stream server, so that it never harms the
-- channels that are only passed on: conversions at once (0: no limit) and
-- the share of the processor all of them may use in percent (0: the agent's
-- default, 80).
ALTER TABLE engine_servers
    ADD COLUMN transcode_max INT NOT NULL DEFAULT 0 CHECK (transcode_max BETWEEN 0 AND 1000),
    ADD COLUMN transcode_cpu INT NOT NULL DEFAULT 0 CHECK (transcode_cpu BETWEEN 0 AND 100);
