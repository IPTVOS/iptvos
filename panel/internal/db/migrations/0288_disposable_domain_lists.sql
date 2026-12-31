-- A throwaway domain can be on several lists: it is kept once per list, so it
-- stays blocked when only one of them drops it or is removed. Before, the
-- first list held it. The lists are fetched in full at their next sync (no
-- ETag), which fills in what the others have.
ALTER TABLE disposable_domains DROP CONSTRAINT IF EXISTS disposable_domains_pkey;
ALTER TABLE disposable_domains ADD PRIMARY KEY (domain, source);
UPDATE settings SET value = regexp_replace(value, '"etag":"([^"\\]|\\.)*"', '"etag":""', 'g') WHERE key = 'email.sources_state';
