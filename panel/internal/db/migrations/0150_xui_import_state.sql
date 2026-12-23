-- XUI importer (beta): a later run brings lines and resellers up to date.
-- state keeps the XUI values the last run saw (a line's sealed password,
-- expiry, status …; a reseller's credits): a value changes here only when
-- XUI changed it since, so what the operator changed meanwhile stays.
ALTER TABLE xui_import_map ADD COLUMN state JSONB;
