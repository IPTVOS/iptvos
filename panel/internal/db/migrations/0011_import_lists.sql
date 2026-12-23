-- Import lists: followed lists (MDBList …) whose titles are added to the
-- wanted list automatically, like Radarr / Sonarr import lists.

CREATE TABLE import_lists (
    id             SERIAL PRIMARY KEY,
    name           TEXT NOT NULL,
    url            TEXT NOT NULL,                       -- list page, e.g. https://mdblist.com/lists/user/slug
    provider       TEXT NOT NULL DEFAULT 'mdblist',
    catalog_key    TEXT NOT NULL DEFAULT '',            -- set when followed from the catalog
    logo_url       TEXT NOT NULL DEFAULT '',
    library_id     INT NOT NULL REFERENCES vod_libraries (id) ON DELETE CASCADE,
    profile_id     INT NOT NULL REFERENCES quality_profiles (id),
    monitor        TEXT NOT NULL DEFAULT 'all' CHECK (monitor IN ('all', 'future', 'none')),
    max_items      INT NOT NULL DEFAULT 50 CHECK (max_items BETWEEN 1 AND 1000), -- top N by the list's order
    auto_add       BOOLEAN NOT NULL DEFAULT true,       -- false = only show the list
    search_on_add  BOOLEAN NOT NULL DEFAULT false,      -- true = search right away (indexer API limits!)
    enabled        BOOLEAN NOT NULL DEFAULT true,
    interval_hours INT NOT NULL DEFAULT 6 CHECK (interval_hours BETWEEN 1 AND 168),
    last_sync_at   TIMESTAMPTZ,
    last_error     TEXT NOT NULL DEFAULT '',
    last_total     INT NOT NULL DEFAULT 0,              -- items in the list at the last sync
    last_added     INT NOT NULL DEFAULT 0,              -- wanted entries created by the last sync
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (url, library_id)
);

-- The list's current content (top N), for the list view.
CREATE TABLE import_list_items (
    list_id   INT NOT NULL REFERENCES import_lists (id) ON DELETE CASCADE,
    tmdb_id   INT NOT NULL,
    rank      INT NOT NULL,
    title     TEXT NOT NULL,
    year      INT,
    poster    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (list_id, tmdb_id)
);

-- Titles removed from the wanted list after a list added them: never re-added.
CREATE TABLE import_exclusions (
    kind       TEXT NOT NULL CHECK (kind IN ('movie', 'series')),
    tmdb_id    INT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, tmdb_id)
);

ALTER TABLE wanted ADD COLUMN IF NOT EXISTS list_id INT REFERENCES import_lists (id) ON DELETE SET NULL;
