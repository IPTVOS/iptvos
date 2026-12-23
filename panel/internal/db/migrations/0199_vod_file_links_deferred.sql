-- #124: deleting a library failed now and then with "insert or update on
-- table engine_vod_files violates foreign key constraint
-- engine_vod_files_episode_id_fkey". A file of a series points at both its
-- title (item_id) and its episode (episode_id), both ON DELETE SET NULL, and
-- the delete reaches it on two paths (library → item → episode). Depending on
-- the order Postgres fires the referential triggers (it goes by the
-- triggers' names, so it differs between databases), the item_id update was
-- checked while episode_id still named the episode the same delete had just
-- removed. The checks of these links now run at the end of the transaction,
-- when every SET NULL has been applied; the actions themselves stay as they
-- are. vod_files (the remote libraries' files) has the same two links.
ALTER TABLE engine_vod_files ALTER CONSTRAINT engine_vod_files_item_id_fkey DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE engine_vod_files ALTER CONSTRAINT engine_vod_files_episode_id_fkey DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE vod_files ALTER CONSTRAINT vod_files_item_id_fkey DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE vod_files ALTER CONSTRAINT vod_files_episode_id_fkey DEFERRABLE INITIALLY DEFERRED;
