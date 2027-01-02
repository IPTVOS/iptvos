-- A package's defaults for the access rules of its lines: the countries and
-- apps (user agents) a line may be used from, the ISP lock and the exemption
-- from the VPN block. A line made with the package gets them; later changes
-- of the package reach its lines only when the operator applies them.
-- line_kinds: the kinds of line the package is for (all, line = app lines
-- only, mag = MAG lines only).
ALTER TABLE packages
    ADD COLUMN allowed_countries TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN allowed_uas       TEXT[] NOT NULL DEFAULT '{}',
    ADD COLUMN isp_lock          BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN allow_vpn         BOOLEAN NOT NULL DEFAULT false,
    ADD COLUMN line_kinds        TEXT NOT NULL DEFAULT 'all' CHECK (line_kinds IN ('all', 'line', 'mag'));

-- users.package_rules: the rules a line has no value of its own for
-- (countries, apps, isp_lock, vpn). Those follow its package when the package
-- is changed or its defaults are applied; a rule somebody set on the line
-- leaves the list and is never overwritten. No package had defaults before,
-- so a rule that is set on a line today was set by hand.
ALTER TABLE users ADD COLUMN package_rules TEXT[] NOT NULL DEFAULT '{countries,apps,isp_lock,vpn}';

UPDATE users SET package_rules = array_remove(ARRAY[
        CASE WHEN cardinality(allowed_countries) = 0 THEN 'countries' END,
        CASE WHEN cardinality(allowed_uas) = 0 THEN 'apps' END,
        CASE WHEN NOT isp_lock THEN 'isp_lock' END,
        CASE WHEN NOT allow_vpn THEN 'vpn' END], NULL)
 WHERE cardinality(allowed_countries) > 0 OR cardinality(allowed_uas) > 0 OR isp_lock OR allow_vpn;
