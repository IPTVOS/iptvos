-- A live channel names its stream servers (#188, the owner's correction of
-- 19 Dec 2026): there are no default servers. The setting goes; channels
-- without a server keep none (nothing is assigned silently): they are "No
-- server" in the panel until the operator gives them one.
DELETE FROM settings WHERE key = 'engine_default_servers';
