-- Every reseller belongs to a super reseller: whoever registers with the
-- operator is a super reseller, a reseller is created by one, a sub-reseller
-- by a reseller. Resellers without a super reseller move up one tier (their
-- sub-resellers with them), so the tree keeps its shape.
ALTER TABLE admins DISABLE TRIGGER admins_tier_check;
UPDATE admins SET role = 'reseller'
 WHERE role = 'subreseller' AND parent_id IN (SELECT id FROM admins WHERE role = 'reseller' AND parent_id IS NULL);
UPDATE admins SET role = 'super_reseller' WHERE role = 'reseller' AND parent_id IS NULL
   AND NOT EXISTS (SELECT 1 FROM admins c WHERE c.parent_id = admins.id AND c.role = 'subreseller');
ALTER TABLE admins ENABLE TRIGGER admins_tier_check;

CREATE OR REPLACE FUNCTION admins_tier_check() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    parent_role TEXT;
BEGIN
    IF NEW.parent_id IS NOT NULL THEN
        SELECT role INTO parent_role FROM admins WHERE id = NEW.parent_id;
    END IF;
    IF NEW.role IN ('owner', 'admin', 'viewer', 'staff', 'super_reseller') AND NEW.parent_id IS NOT NULL THEN
        RAISE EXCEPTION 'tier: % has no parent account', NEW.role USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.role = 'reseller' AND parent_role IS DISTINCT FROM 'super_reseller' THEN
        RAISE EXCEPTION 'tier: the parent of a reseller is a super reseller' USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.role = 'subreseller' AND parent_role IS DISTINCT FROM 'reseller' THEN
        RAISE EXCEPTION 'tier: the parent of a sub-reseller is a reseller' USING ERRCODE = 'check_violation';
    END IF;
    IF TG_OP = 'UPDATE' AND NEW.role <> OLD.role AND EXISTS (
        SELECT 1 FROM admins c WHERE c.parent_id = NEW.id AND NOT (
            (NEW.role = 'super_reseller' AND c.role = 'reseller') OR (NEW.role = 'reseller' AND c.role = 'subreseller'))
    ) THEN
        RAISE EXCEPTION 'tier: the sub-accounts do not fit the new role' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
