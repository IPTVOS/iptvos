-- The shop's visitor statistics keep the keyword of a paid click (utm_term).
ALTER TABLE hits ADD COLUMN IF NOT EXISTS term TEXT NOT NULL DEFAULT '';
