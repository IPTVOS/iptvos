-- Role "staff": team member with rights per area (admins.permissions).
ALTER TABLE admins DROP CONSTRAINT admins_role_check;
ALTER TABLE admins ADD CONSTRAINT admins_role_check
    CHECK (role IN ('owner', 'admin', 'viewer', 'staff', 'reseller', 'subreseller'));
