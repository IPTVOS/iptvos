-- Staff accounts with custom rights per panel area (role "staff").
ALTER TABLE admins ADD COLUMN permissions JSONB NOT NULL DEFAULT '{}';
