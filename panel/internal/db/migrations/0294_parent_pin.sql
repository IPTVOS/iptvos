-- The parental PIN a box or portal app gets with its profile ('' = 0000, as
-- before). The protocol hands it to the box as it is: no secret of the line.
ALTER TABLE users ADD COLUMN IF NOT EXISTS parent_pin TEXT NOT NULL DEFAULT '';
