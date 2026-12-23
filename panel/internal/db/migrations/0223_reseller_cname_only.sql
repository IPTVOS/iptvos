-- A reseller's own domain is a CNAME to Main only (owner, 20 Dec 2026:
-- "Bayi => sadece Main domaine CNAME çakar.. MAİNDEN herşey çalışmalı BU
-- XUI de de böyledi"). The player API, playlists, the guide, the set-top
-- box portal, the customer area and the streams all answer on Main under
-- the reseller's name; Main sends the streams on to the load balancers as
-- for every viewer. Resellers no longer add their own play domains to the
-- stream servers (#190's "Own play domains" right) and never see the
-- servers' addresses.
--
-- The resellers' rows (added_by 'reseller') stay as the operator's rows for
-- the same reseller: the operator sees and removes them on the server's
-- Addresses tab, viewers who use them keep playing. With them go the
-- column that told them apart, the unique index on their names, the rate
-- limit log and the right in the groups and the accounts' overrides.
UPDATE engine_play_addresses SET added_by = 'operator' WHERE added_by = 'reseller';

DROP INDEX IF EXISTS engine_play_addresses_reseller_name;
ALTER TABLE engine_play_addresses DROP COLUMN added_by;
DROP TABLE IF EXISTS engine_play_domain_log;

UPDATE reseller_groups SET rights = rights - 'play_domains' WHERE rights ? 'play_domains';
UPDATE admins SET rights_override = rights_override - 'play_domains' WHERE rights_override ? 'play_domains';
