-- The per-account switches brand_allowed and api_allowed become permissions
-- (K-244, plan 23): the reseller groups and an account's override carry
-- "brand" and "api", nothing else. An account below another that was not
-- allowed its own brand, or had the API switched off, keeps that as an
-- override of its permissions.
UPDATE admins SET rights_override = rights_override
    || CASE WHEN parent_id IS NOT NULL AND NOT brand_allowed AND NOT rights_override ? 'brand'
            THEN '{"brand": false}'::jsonb ELSE '{}'::jsonb END
    || CASE WHEN NOT api_allowed THEN '{"api": false}'::jsonb ELSE '{}'::jsonb END
 WHERE role = 'reseller';

ALTER TABLE admins DROP COLUMN brand_allowed;
ALTER TABLE admins DROP COLUMN api_allowed;
