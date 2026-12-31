-- The note the reseller above an account keeps about it, apart from the
-- team's (admins.notes). Only the account that wrote it reads it, so an
-- account moved in the tree does not take it along to another one.
ALTER TABLE admins ADD COLUMN parent_notes TEXT NOT NULL DEFAULT '';
ALTER TABLE admins ADD COLUMN parent_notes_by BIGINT REFERENCES admins(id) ON DELETE SET NULL;
