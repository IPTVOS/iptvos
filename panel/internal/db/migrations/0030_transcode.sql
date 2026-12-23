-- On-the-fly transcoding of streams (optional; the default stays a remux
-- without re-encoding) and a logo overlay, which needs transcoding.
CREATE TABLE transcode_profiles (
    id          SERIAL PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    height      INT     NOT NULL DEFAULT 0 CHECK (height IN (0, 360, 480, 576, 720, 1080)),  -- 0 = as the source
    video_kbps  INT     NOT NULL DEFAULT 0 CHECK (video_kbps BETWEEN 0 AND 50000),          -- 0 = by height
    fps         INT     NOT NULL DEFAULT 0 CHECK (fps IN (0, 25, 30, 50, 60)),               -- 0 = as the source
    preset      TEXT    NOT NULL DEFAULT 'veryfast'
                CHECK (preset IN ('ultrafast', 'superfast', 'veryfast', 'faster', 'fast', 'medium')),
    audio_kbps  INT     NOT NULL DEFAULT 128 CHECK (audio_kbps BETWEEN 32 AND 512),
    deinterlace BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO transcode_profiles (name, height, video_kbps) VALUES
    ('1080p · 5 Mbit/s', 1080, 5000),
    ('720p · 2.5 Mbit/s', 720, 2500),
    ('480p mobile · 1 Mbit/s', 480, 1000);

ALTER TABLE streams
    ADD COLUMN transcode_profile_id INT REFERENCES transcode_profiles(id) ON DELETE SET NULL,
    ADD COLUMN overlay_logo     TEXT NOT NULL DEFAULT '',
    ADD COLUMN overlay_position TEXT NOT NULL DEFAULT 'top-right'
               CHECK (overlay_position IN ('top-left', 'top-right', 'bottom-left', 'bottom-right')),
    ADD COLUMN overlay_size     INT  NOT NULL DEFAULT 12 CHECK (overlay_size BETWEEN 3 AND 40),   -- % of the width
    ADD COLUMN overlay_opacity  INT  NOT NULL DEFAULT 85 CHECK (overlay_opacity BETWEEN 10 AND 100);
