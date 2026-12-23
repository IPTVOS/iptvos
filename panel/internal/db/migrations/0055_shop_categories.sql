-- Shop like the big VPN providers: categories in a top navigation, plan
-- cards with the price per month and the saving, a featured plan, feature
-- points, trust points and an FAQ – all set in the panel.

CREATE TABLE shop_categories (
    id          SERIAL PRIMARY KEY,
    name        TEXT    NOT NULL,
    slug        TEXT    NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{1,40}$'),
    icon        TEXT    NOT NULL DEFAULT 'tv',     -- tv | users | monitor | radio | globe | trophy | film | star
    headline    TEXT    NOT NULL DEFAULT '',
    description TEXT    NOT NULL DEFAULT '',
    enabled     BOOLEAN NOT NULL DEFAULT true,
    sort_order  INT     NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE packages ADD COLUMN shop_category_id INT REFERENCES shop_categories(id) ON DELETE SET NULL;
ALTER TABLE packages ADD COLUMN featured BOOLEAN NOT NULL DEFAULT false;   -- "most popular" in its category
ALTER TABLE packages ADD COLUMN features TEXT    NOT NULL DEFAULT '';      -- feature points, one per line
ALTER TABLE restream_packages ADD COLUMN shop_category_id INT REFERENCES shop_categories(id) ON DELETE SET NULL;
ALTER TABLE restream_packages ADD COLUMN featured BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE restream_packages ADD COLUMN features TEXT    NOT NULL DEFAULT '';

-- Shop page texts: headline, subline, trust points (one per line) and the FAQ ([{q, a}]).
ALTER TABLE billing_config ADD COLUMN shop_headline TEXT  NOT NULL DEFAULT '';
ALTER TABLE billing_config ADD COLUMN shop_subline  TEXT  NOT NULL DEFAULT '';
ALTER TABLE billing_config ADD COLUMN shop_trust    TEXT  NOT NULL DEFAULT '';
ALTER TABLE billing_config ADD COLUMN shop_faq      JSONB NOT NULL DEFAULT '[]';
