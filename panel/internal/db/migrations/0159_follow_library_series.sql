-- Every series in the libraries is followed on its own (wanted, source
-- 'library', new episodes only). A series taken off the wishlist by hand stays
-- unfollowed (until NULL); one TMDB could not load is tried again after `until`.
CREATE TABLE follow_skip (
    library_id INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    tmdb_id    INT NOT NULL,
    until      TIMESTAMPTZ,
    PRIMARY KEY (library_id, tmdb_id)
);
