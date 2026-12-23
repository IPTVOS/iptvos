-- Usenet downloads are no longer part of the panel (owner, 20 Dec 2026,
-- K-262): indexers, download clients (nzbfast on the load balancers),
-- quality profiles, the wishlist and its calendar, followed lists, the
-- download queue and the release blocklist go, with their settings. The
-- panel is in development and runs nowhere live (K-247): their rows are
-- dropped, not kept. Requests stay: an approved one becomes available when
-- the operator has added the title to a library.

ALTER TABLE requests DROP COLUMN IF EXISTS wanted_id;
ALTER TABLE engine_vod_files DROP COLUMN IF EXISTS download_id,
    DROP COLUMN IF EXISTS meta_tmdb, DROP COLUMN IF EXISTS meta_title, DROP COLUMN IF EXISTS meta_year,
    DROP COLUMN IF EXISTS meta_season, DROP COLUMN IF EXISTS meta_episode, DROP COLUMN IF EXISTS meta_resolution;
ALTER TABLE vod_libraries DROP COLUMN IF EXISTS profile_id;
ALTER TABLE engine_servers DROP COLUMN IF EXISTS download_client;

DROP TABLE IF EXISTS adult_studio_rules, release_blocklist, downloads, wanted_episodes,
    import_list_items, import_exclusions, follow_skip, indexer_usage, vendor_pool;
DROP TABLE IF EXISTS import_lists, wanted, download_clients, indexers, quality_profiles;

DELETE FROM settings WHERE key IN ('acq_search_hours', 'acq_searches_per_cycle', 'acq_follow_library',
    'requests_auto_approve', 'retain_downloads_days', 'retain_blocklist_days');
