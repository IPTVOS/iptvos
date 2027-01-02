-- Watch Folders the panel manages on the stream servers (streamlink/watch.go):
-- a directory of a server that is scanned for new movies or series, and what
-- a file found there becomes (library, category, language). The server
-- checks the path itself and only reads it. Removing a row removes no file
-- and no title.
CREATE TABLE engine_watch_folders (
    id          BIGSERIAL PRIMARY KEY,
    server_id   INT NOT NULL REFERENCES engine_servers (id) ON DELETE CASCADE,
    path        TEXT NOT NULL,
    kind        TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    library_id  INT REFERENCES vod_libraries (id) ON DELETE SET NULL,   -- NULL: the first library of its kind
    category_id INT REFERENCES categories (id) ON DELETE SET NULL,
    bouquet_ids INT[] NOT NULL DEFAULT '{}',    -- the category is kept in these bouquets
    language    TEXT NOT NULL DEFAULT '',       -- vod_items.language of a new title
    enabled     BOOLEAN NOT NULL DEFAULT true,
    -- a random name beside the number: the server keeps it with what it finds,
    -- so a number that meets another folder (a panel restored from a backup)
    -- never gives that folder the other one's files
    key         TEXT NOT NULL DEFAULT replace(gen_random_uuid()::text, '-', ''),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (server_id, path)
);

-- the Watch Folder of the panel that found a file
ALTER TABLE engine_vod_files ADD COLUMN watch_folder BIGINT REFERENCES engine_watch_folders (id) ON DELETE SET NULL;
