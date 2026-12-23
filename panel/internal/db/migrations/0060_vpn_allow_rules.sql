-- The VPN block's "never block" networks join the Never block list of the
-- Security tab (it wins over every check, the VPN block included).
INSERT INTO net_rules (kind, value, note, created_by)
SELECT 'allow_asn', regexp_replace(upper(trim(split_part(l, '#', 1))), '^AS', ''), 'imported (VPN)', 'system'
FROM settings, regexp_split_to_table(value, E'\n') AS l
WHERE key = 'vpn_allow_asns' AND regexp_replace(upper(trim(split_part(l, '#', 1))), '^AS', '') ~ '^[0-9]+$'
ON CONFLICT DO NOTHING;
DELETE FROM settings WHERE key = 'vpn_allow_asns';
