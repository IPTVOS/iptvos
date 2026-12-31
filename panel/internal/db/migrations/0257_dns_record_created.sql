-- Whether the panel created the DNS record of a managed domain at Cloudflare
-- (only such a record is deleted with the domain). For records managed
-- before it is not known: they stay.
ALTER TABLE domains ADD COLUMN IF NOT EXISTS cf_record_created BOOLEAN NOT NULL DEFAULT FALSE;
