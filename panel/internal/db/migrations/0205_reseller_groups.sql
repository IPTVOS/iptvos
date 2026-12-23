-- Resellers in groups and an unlimited tree (K-243 … K-247, plan 23): one
-- role "reseller" replaces the three tiers (super_reseller → reseller →
-- subreseller). The tier becomes a group and the place in the tree. Groups
-- carry the rights, an account may override single rights (rights_override,
-- only the keys set), and the account above sets the credit price of a
-- package for each account below it (reseller_prices; top-level accounts:
-- the team).

CREATE TABLE reseller_groups (
    id         SERIAL PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE CHECK (length(name) BETWEEN 1 AND 60),
    sort       INT  NOT NULL DEFAULT 0,
    color      TEXT NOT NULL DEFAULT '',
    -- create_subs, sub_groups (group ids), packages (package ids, [] = all),
    -- trials_per_day, trials_max_active (null = the panel's default), brand,
    -- api, delete_lines
    rights     JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(rights) = 'object'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

INSERT INTO reseller_groups (name, sort, rights) VALUES
    ('Master Reseller', 1, '{"create_subs": true, "sub_groups": [], "packages": [], "trials_per_day": null, "trials_max_active": null, "brand": true, "api": true, "delete_lines": true}'),
    ('Reseller', 2, '{"create_subs": true, "sub_groups": [], "packages": [], "trials_per_day": null, "trials_max_active": null, "brand": true, "api": true, "delete_lines": true}'),
    ('Subreseller', 3, '{"create_subs": false, "sub_groups": [], "packages": [], "trials_per_day": null, "trials_max_active": null, "brand": false, "api": false, "delete_lines": true}');
UPDATE reseller_groups SET rights = jsonb_set(rights, '{sub_groups}', jsonb_build_array((SELECT id FROM reseller_groups WHERE name = 'Reseller')))
 WHERE name = 'Master Reseller';
UPDATE reseller_groups SET rights = jsonb_set(rights, '{sub_groups}', jsonb_build_array((SELECT id FROM reseller_groups WHERE name = 'Subreseller')))
 WHERE name = 'Reseller';

ALTER TABLE admins ADD COLUMN group_id INT REFERENCES reseller_groups (id) ON DELETE RESTRICT;
ALTER TABLE admins ADD COLUMN rights_override JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(rights_override) = 'object');
CREATE INDEX admins_group_idx ON admins (group_id);

-- The tiers go: no trigger on the tier above, one role, a group per tier.
DROP TRIGGER admins_tier_check ON admins;
DROP FUNCTION admins_tier_check();
ALTER TABLE admins DROP CONSTRAINT admins_subreseller_parent;
ALTER TABLE admins DROP CONSTRAINT admins_role_check;

UPDATE admins SET group_id = (SELECT id FROM reseller_groups g WHERE g.name = CASE admins.role
        WHEN 'super_reseller' THEN 'Master Reseller' WHEN 'reseller' THEN 'Reseller' ELSE 'Subreseller' END),
    -- a sub-reseller the account above allowed its own brand keeps it
    rights_override = CASE WHEN role = 'subreseller' AND brand_allowed THEN '{"brand": true}'::jsonb ELSE '{}'::jsonb END,
    role = 'reseller'
 WHERE role IN ('super_reseller', 'reseller', 'subreseller');

-- The test line rules of an account become overrides of its rights.
UPDATE admins a SET rights_override = a.rights_override
    || CASE WHEN NOT t.enabled THEN jsonb_build_object('trials_per_day', 0)
            WHEN t.per_day IS NOT NULL THEN jsonb_build_object('trials_per_day', t.per_day) ELSE '{}'::jsonb END
    || CASE WHEN t.max_active IS NOT NULL THEN jsonb_build_object('trials_max_active', t.max_active) ELSE '{}'::jsonb END
  FROM account_trials t WHERE t.admin_id = a.id AND a.role = 'reseller';
DROP TABLE account_trials;

ALTER TABLE admins ADD CONSTRAINT admins_role_check CHECK (role IN ('owner', 'admin', 'viewer', 'staff', 'reseller'));
-- Every reseller is in a group, team accounts in none and below nobody.
ALTER TABLE admins ADD CONSTRAINT admins_reseller_group CHECK ((role = 'reseller') = (group_id IS NOT NULL));
ALTER TABLE admins ADD CONSTRAINT admins_team_no_parent CHECK (role = 'reseller' OR parent_id IS NULL);

-- The tree: a reseller's parent is a reseller, any depth, never a cycle.
CREATE FUNCTION admins_tree_check() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.parent_id IS NOT NULL THEN
        IF NOT EXISTS (SELECT 1 FROM admins WHERE id = NEW.parent_id AND role = 'reseller') THEN
            RAISE EXCEPTION 'tree: the parent of a reseller is a reseller' USING ERRCODE = 'check_violation';
        END IF;
        IF TG_OP = 'UPDATE' AND NEW.parent_id IS DISTINCT FROM OLD.parent_id THEN
            -- one tree change at a time, so two moves cannot close a loop together
            PERFORM pg_advisory_xact_lock(hashtext('admins_tree'));
            IF EXISTS (
                WITH RECURSIVE up AS (
                    SELECT id, parent_id, 0 AS depth FROM admins WHERE id = NEW.parent_id
                    UNION ALL
                    SELECT a.id, a.parent_id, up.depth + 1 FROM admins a JOIN up ON a.id = up.parent_id WHERE up.depth < 10000
                ) SELECT 1 FROM up WHERE id = NEW.id
            ) THEN
                RAISE EXCEPTION 'tree: an account cannot sit below itself' USING ERRCODE = 'check_violation';
            END IF;
        END IF;
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.role <> 'reseller' AND EXISTS (SELECT 1 FROM admins c WHERE c.parent_id = NEW.id) THEN
        RAISE EXCEPTION 'tree: an account with sub-accounts stays a reseller' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER admins_tree_check BEFORE INSERT OR UPDATE OF role, parent_id ON admins
    FOR EACH ROW EXECUTE FUNCTION admins_tree_check();

-- A yes/no right (brand, api, create_subs, delete_lines) of an account as
-- far as the SQL needs it: the account and every account above it have it
-- (each its override, else its group's value). The same as
-- store.ResolveRights for these keys; a team account has none.
CREATE FUNCTION reseller_right(acc BIGINT, k TEXT) RETURNS boolean LANGUAGE sql STABLE AS $$
    WITH RECURSIVE up AS (
        SELECT id, parent_id, group_id, rights_override, 0 AS depth FROM admins WHERE id = acc AND role = 'reseller'
        UNION ALL
        SELECT a.id, a.parent_id, a.group_id, a.rights_override, up.depth + 1
          FROM admins a JOIN up ON a.id = up.parent_id WHERE up.depth < 10000
    )
    SELECT COALESCE(bool_and(COALESCE(
               CASE WHEN jsonb_typeof(up.rights_override -> k) = 'boolean' THEN (up.rights_override ->> k)::boolean END,
               CASE WHEN jsonb_typeof(g.rights -> k) = 'boolean' THEN (g.rights ->> k)::boolean END,
               false)), false)
      FROM up LEFT JOIN reseller_groups g ON g.id = up.group_id
$$;

-- The credit price of a package for an account, set by the account above it
-- (top-level accounts: the team). No row: the package's own credits.
CREATE TABLE reseller_prices (
    account_id BIGINT NOT NULL REFERENCES admins (id) ON DELETE CASCADE,
    package_id INT    NOT NULL REFERENCES packages (id) ON DELETE CASCADE,
    credits    INT    NOT NULL CHECK (credits BETWEEN 0 AND 1000000),
    PRIMARY KEY (account_id, package_id)
);
