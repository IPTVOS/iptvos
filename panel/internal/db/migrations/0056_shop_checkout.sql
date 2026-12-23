-- Checkout page with options, live and VOD restream, paid trials and
-- translated shop content (English is the main language, other languages
-- are optional translations).

-- Restream packages: live channels or VOD (movies / series); a trial package
-- runs trial_days days for its price instead of being sold per month.
ALTER TABLE restream_packages ADD COLUMN kind TEXT NOT NULL DEFAULT 'live' CHECK (kind IN ('live', 'vod'));
ALTER TABLE restream_packages ADD COLUMN trial_days INT NOT NULL DEFAULT 0 CHECK (trial_days BETWEEN 0 AND 30);
ALTER TABLE restream_packages ADD COLUMN translations JSONB NOT NULL DEFAULT '{}';

-- Line packages: extra connections in the checkout (price per extra
-- connection for the package's duration; 0 = not offered) and translations.
ALTER TABLE packages ADD COLUMN extra_conn_cents INT NOT NULL DEFAULT 0 CHECK (extra_conn_cents >= 0);
ALTER TABLE packages ADD COLUMN extra_conn_max   INT NOT NULL DEFAULT 0 CHECK (extra_conn_max BETWEEN 0 AND 20);
ALTER TABLE packages ADD COLUMN translations     JSONB NOT NULL DEFAULT '{}';

ALTER TABLE shop_categories ADD COLUMN translations JSONB NOT NULL DEFAULT '{}';

-- Extra connections bought on top of the package (kept on renewals).
ALTER TABLE users  ADD COLUMN extra_connections INT NOT NULL DEFAULT 0 CHECK (extra_connections >= 0);
ALTER TABLE orders ADD COLUMN extra_connections INT NOT NULL DEFAULT 0 CHECK (extra_connections >= 0);

-- A live restream order can bring a VOD restream line along (with a discount).
ALTER TABLE orders ADD COLUMN addon_package_id INT    REFERENCES restream_packages(id) ON DELETE SET NULL;
ALTER TABLE orders ADD COLUMN addon_user_id    BIGINT REFERENCES users(id) ON DELETE SET NULL;

-- Shop texts in other languages ({lang: {headline, subline, trust, faq}}) and
-- the discount of the VOD add-on.
ALTER TABLE billing_config ADD COLUMN shop_translations     JSONB NOT NULL DEFAULT '{}';
ALTER TABLE billing_config ADD COLUMN restream_vod_discount INT   NOT NULL DEFAULT 10 CHECK (restream_vod_discount BETWEEN 0 AND 90);
