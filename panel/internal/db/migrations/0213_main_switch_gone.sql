-- No switch takes Main out (#188, the owner's correction of 19 Dec 2026):
-- as in XUI, Main is one of the stream servers a channel's server list or
-- the default servers (engine_default_servers) can name, like any load
-- balancer. A channel without a list runs on the default servers, else on
-- every active load balancer, else on Main (a one-server install). What
-- 0210 added goes: the "Main serves viewers" column and the "Add load
-- balancer" question's pending switch-off.
ALTER TABLE engine_servers DROP COLUMN IF EXISTS serves_viewers;
DELETE FROM settings WHERE key = 'engine_main_off_on_enroll';
