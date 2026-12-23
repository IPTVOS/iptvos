-- The VOD add-on discount belongs to the live restream package: bigger live
-- packages can give more off on VOD (was one setting for the whole shop).
ALTER TABLE restream_packages ADD COLUMN vod_discount INT NOT NULL DEFAULT 10 CHECK (vod_discount BETWEEN 0 AND 90);
UPDATE restream_packages SET vod_discount = (SELECT restream_vod_discount FROM billing_config WHERE id = 1) WHERE kind = 'live';
ALTER TABLE billing_config DROP COLUMN restream_vod_discount;
