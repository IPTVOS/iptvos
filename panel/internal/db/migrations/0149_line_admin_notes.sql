-- Admin notes of a line: seen and written by the team only, never by the
-- reseller who owns the line (notes stays the reseller's). Redacted in the
-- edge feed.
ALTER TABLE users ADD COLUMN admin_notes TEXT NOT NULL DEFAULT '';
