-- Three reseller tiers: super reseller (deals with the operator) → reseller
-- (deals with its super reseller, or directly with the operator) →
-- sub-reseller (deals with its reseller). Nothing deeper.

ALTER TABLE admins DROP CONSTRAINT IF EXISTS admins_role_check;
ALTER TABLE admins ADD CONSTRAINT admins_role_check
    CHECK (role IN ('owner', 'admin', 'viewer', 'staff', 'super_reseller', 'reseller', 'subreseller'));

-- The parent must be the tier above: checked on every insert and change, also
-- for the children of an account whose role changes.
CREATE FUNCTION admins_tier_check() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    parent_role TEXT;
BEGIN
    IF NEW.parent_id IS NOT NULL THEN
        SELECT role INTO parent_role FROM admins WHERE id = NEW.parent_id;
    END IF;
    IF NEW.role IN ('owner', 'admin', 'viewer', 'staff', 'super_reseller') AND NEW.parent_id IS NOT NULL THEN
        RAISE EXCEPTION 'tier: % has no parent account', NEW.role USING ERRCODE = 'check_violation';
    END IF;
    IF NEW.role = 'reseller' AND NEW.parent_id IS NOT NULL AND parent_role IS DISTINCT FROM 'super_reseller' THEN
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
CREATE TRIGGER admins_tier_check BEFORE INSERT OR UPDATE OF role, parent_id ON admins
    FOR EACH ROW EXECUTE FUNCTION admins_tier_check();
