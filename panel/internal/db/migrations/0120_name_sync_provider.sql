-- Title sync follows a provider's playlist: a channel without a provider cannot be
-- synced, so the flag is off there (it showed "name follows the provider" wrongly).
UPDATE streams SET name_sync = false WHERE name_sync AND provider_id IS NULL;
