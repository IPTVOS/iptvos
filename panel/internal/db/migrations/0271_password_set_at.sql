-- When an account's password was last set; NULL: not since this column exists.
ALTER TABLE admins ADD COLUMN IF NOT EXISTS password_set_at TIMESTAMPTZ;
ALTER TABLE customers ADD COLUMN IF NOT EXISTS password_set_at TIMESTAMPTZ;
