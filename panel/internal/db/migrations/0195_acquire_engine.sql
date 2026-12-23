-- Automatic downloads on the 2.0 stream servers (#109, K-225): a download
-- client runs on a stream server (server_id; its node_id of 1.x is no longer
-- needed); a finished download becomes a VOD import on that server (an
-- engine_vod_files row of source 'path' with the request's metadata), and
-- the download follows that import's state (downloads.vod_file_id).
ALTER TABLE download_clients
    ALTER COLUMN node_id DROP NOT NULL,
    ADD COLUMN server_id INT REFERENCES engine_servers (id) ON DELETE SET NULL;

ALTER TABLE downloads
    ADD COLUMN vod_file_id BIGINT REFERENCES engine_vod_files (id) ON DELETE SET NULL;

-- What a file's title is made from when it is known (a download: the
-- wanted title's TMDB id, title, year, season and episode, the release's
-- resolution) instead of reading it from the file name.
ALTER TABLE engine_vod_files
    ADD COLUMN download_id BIGINT REFERENCES downloads (id) ON DELETE SET NULL,
    ADD COLUMN meta_tmdb INT,
    ADD COLUMN meta_title TEXT NOT NULL DEFAULT '',
    ADD COLUMN meta_year INT,
    ADD COLUMN meta_season INT,
    ADD COLUMN meta_episode INT,
    ADD COLUMN meta_resolution INT NOT NULL DEFAULT 0;
CREATE INDEX engine_vod_files_download ON engine_vod_files (download_id) WHERE download_id IS NOT NULL;
