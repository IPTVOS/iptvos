-- 24/7 channels play more than library titles: a single file of a library
-- folder, or a whole folder (its files in natural order, files added later
-- included) – always inside the library folders of the load balancers.
ALTER TABLE playout_items ALTER COLUMN item_id DROP NOT NULL;
ALTER TABLE playout_items
    ADD COLUMN file_id          BIGINT REFERENCES vod_files (id) ON DELETE CASCADE,
    ADD COLUMN folder_root_id   INT    REFERENCES vod_roots (id) ON DELETE CASCADE,
    ADD COLUMN folder_prefix    TEXT,               -- '' = the whole root, else 'dir/sub/'
    ADD COLUMN folder_recursive BOOLEAN NOT NULL DEFAULT true,
    ADD CONSTRAINT playout_items_one_source CHECK (num_nonnulls(item_id, file_id, folder_root_id) = 1);
CREATE INDEX playout_items_file ON playout_items (file_id);
