-- Reseller branding (white label): under the reseller's own domain (dns),
-- the customer area, web player, set-top box portal and reseller panel show
-- the reseller's name, logo and colour instead of the operator's.
ALTER TABLE admins
    ADD COLUMN brand_name    TEXT NOT NULL DEFAULT '',
    ADD COLUMN brand_logo    TEXT NOT NULL DEFAULT '',  -- /brand/<file> (uploaded) or https URL
    ADD COLUMN brand_color   TEXT NOT NULL DEFAULT '',  -- #rrggbb
    ADD COLUMN brand_support TEXT NOT NULL DEFAULT '';  -- contact shown to customers
