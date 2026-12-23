-- Audio of a transcoding profile (IPT-265): copy the source's tracks where
-- the stream path can carry them (the default, as a remux does), AAC stereo
-- at the profile's bitrate, or AAC with the source's channels (5.1 stays 5.1).
ALTER TABLE transcode_profiles
    ADD COLUMN audio TEXT NOT NULL DEFAULT 'copy' CHECK (audio IN ('copy', 'aac', 'aac51'));
