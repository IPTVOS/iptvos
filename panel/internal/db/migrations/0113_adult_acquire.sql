-- Adult Content downloads: the indexers' categories for it (Newznab: 6000 = XXX).
ALTER TABLE indexers ADD COLUMN adult_cats TEXT NOT NULL DEFAULT '6000';
