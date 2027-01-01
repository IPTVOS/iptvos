-- What the tools that delete lines by themselves need to be sure (Tools ›
-- Delete test lines, Delete lines never used, Delete expired test lines).
--
-- first_used_at: when a line was first used (an address of it was seen, a
--   stream server reported it watching, its first use started its time).
--   Kept for good, unlike the history of its addresses.
-- use_tracked: the panel has noted the line's use since the line was made.
--   False for every line that is here already: what was before this day is
--   not known for sure, whatever the history holds. New lines: true.
-- trial_until: where the trial put a test line's end when it was made.
--   A line whose end moves beyond it is no test line any more: the trigger
--   below clears is_trial, whoever moves the end (an extension by days, a
--   new end date, the API, an import).
ALTER TABLE users ADD COLUMN first_used_at TIMESTAMPTZ,
                  ADD COLUMN use_tracked BOOLEAN NOT NULL DEFAULT false,
                  ADD COLUMN trial_until TIMESTAMPTZ;
ALTER TABLE users ALTER COLUMN use_tracked SET DEFAULT true;

UPDATE users u SET first_used_at = x.at
  FROM (SELECT user_id, min(first_seen) AS at FROM line_ips GROUP BY user_id) x WHERE x.user_id = u.id;
UPDATE users SET first_used_at = started_at WHERE first_used_at IS NULL AND started_at IS NOT NULL;

-- The test lines there are: the mark only where the end is still within the
-- length of the line's trial package, and the line did not come with an import.
UPDATE users u SET trial_until = u.exp_date
  FROM packages p
 WHERE u.is_trial AND p.id = u.package_id AND p.is_trial AND u.exp_date IS NOT NULL AND u.start_hours IS NULL
   AND u.exp_date <= u.created_at + make_interval(hours => COALESCE(p.trial_hours, p.duration_days * 24)) + interval '5 minutes'
   AND NOT EXISTS (SELECT 1 FROM xui_import_map m WHERE m.kind = 'line' AND m.local_id = u.id);

CREATE FUNCTION users_trial_outgrown() RETURNS trigger AS $$
BEGIN
  IF OLD.is_trial AND NEW.is_trial AND OLD.exp_date IS NOT NULL AND NEW.exp_date IS DISTINCT FROM OLD.exp_date
     AND (NEW.exp_date IS NULL OR NEW.exp_date > COALESCE(OLD.trial_until, OLD.exp_date)) THEN
    NEW.is_trial := false;
    NEW.trial_converted_at := COALESCE(NEW.trial_converted_at, now());
  END IF;
  RETURN NEW;
END $$ LANGUAGE plpgsql;
CREATE TRIGGER users_trial_outgrown BEFORE UPDATE OF exp_date ON users
  FOR EACH ROW EXECUTE FUNCTION users_trial_outgrown();

-- "Has this line an order?" is asked per line: by the line it extends too.
CREATE INDEX orders_addon_user ON orders (addon_user_id) WHERE addon_user_id IS NOT NULL;
