-- White label down the reseller tree. An account's brand (name, logo,
-- colour, support text) and domain (DNS) are inherited from the nearest
-- account above that has its own – unless the account may brand itself:
-- accounts without a parent always may, the others when the account above
-- (or the team) allows it.
ALTER TABLE admins ADD COLUMN brand_allowed BOOLEAN NOT NULL DEFAULT false;

-- Accounts below another that already have their own brand or domain keep it.
UPDATE admins SET brand_allowed = true
 WHERE parent_id IS NOT NULL AND (brand_name <> '' OR dns <> '');
