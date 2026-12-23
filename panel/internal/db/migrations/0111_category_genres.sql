-- How many genre categories a title lands in (its first – primary – genres
-- by TMDB's order; 0 = all of them), and how many titles a genre needs before
-- it gets a category (smaller ones fold into the others).
ALTER TABLE vod_libraries
    ADD COLUMN IF NOT EXISTS cat_genres INT NOT NULL DEFAULT 2,
    ADD COLUMN IF NOT EXISTS cat_min    INT NOT NULL DEFAULT 1;
