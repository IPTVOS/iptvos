-- Streams can belong to several categories; bouquets can include whole
-- categories (every stream in them, now and in the future).

CREATE TABLE stream_categories (
    stream_id   BIGINT NOT NULL REFERENCES streams (id) ON DELETE CASCADE,
    category_id INT    NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
    PRIMARY KEY (stream_id, category_id)
);
CREATE INDEX stream_categories_category_idx ON stream_categories (category_id);

-- streams.category_id stays as the "primary" category (first one) for
-- compatibility; backfill the new table from it.
INSERT INTO stream_categories (stream_id, category_id)
SELECT id, category_id FROM streams WHERE category_id IS NOT NULL;

CREATE TABLE bouquet_categories (
    bouquet_id  INT NOT NULL REFERENCES bouquets (id) ON DELETE CASCADE,
    category_id INT NOT NULL REFERENCES categories (id) ON DELETE CASCADE,
    PRIMARY KEY (bouquet_id, category_id)
);
CREATE INDEX bouquet_categories_category_idx ON bouquet_categories (category_id);

-- Import de-duplication looks streams up by source URL.
CREATE INDEX streams_source_url_idx ON streams (source_url);
