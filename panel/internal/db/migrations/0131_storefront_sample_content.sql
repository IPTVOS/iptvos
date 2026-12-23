-- A new storefront gets demo posts and reviews (IPT-135), marked as sample:
-- the editor's preview shows them, the live site never does, and the health
-- check lists them until they are rewritten or deleted.

ALTER TABLE storefront_posts ADD COLUMN sample BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE storefront_reviews ADD COLUMN sample BOOLEAN NOT NULL DEFAULT false;
