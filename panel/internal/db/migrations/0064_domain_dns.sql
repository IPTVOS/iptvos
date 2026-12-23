-- DNS records managed through the Cloudflare API: the panel creates the
-- domain's A / AAAA record pointing to its server and keeps it up to date.
ALTER TABLE domains ADD COLUMN dns_managed  BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE domains ADD COLUMN cf_zone_id   TEXT    NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN cf_record_id TEXT    NOT NULL DEFAULT '';
ALTER TABLE domains ADD COLUMN dns_target   TEXT    NOT NULL DEFAULT ''; -- the address the record points to
ALTER TABLE domains ADD COLUMN dns_error    TEXT    NOT NULL DEFAULT '';
