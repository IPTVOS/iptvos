-- Storefronts: several branded shops per panel, each on its own domains with
-- its own theme, language, currency, pages and prices (docs/plans/storefronts.md).
-- The single shop of before becomes the default storefront (0127).

CREATE TABLE storefronts (
    id            BIGSERIAL PRIMARY KEY,
    slug          TEXT NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{1,40}$'),
    name          TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    -- owner_id NULL = the operator's; else the reseller account that runs it
    owner_id      BIGINT REFERENCES admins (id) ON DELETE CASCADE,
    status        TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published', 'disabled')),
    is_default    BOOLEAN NOT NULL DEFAULT false,
    is_template   BOOLEAN NOT NULL DEFAULT false, -- resellers may start a shop from it
    -- landing: 'spa' = "/" opens the React shop (the shop of before), 'ssr' = the rendered pages
    landing       TEXT NOT NULL DEFAULT 'ssr' CHECK (landing IN ('spa', 'ssr')),
    theme_id      TEXT NOT NULL DEFAULT 'cinema',
    tokens        JSONB NOT NULL DEFAULT '{}',
    logo          TEXT NOT NULL DEFAULT '',
    logo_dark     TEXT NOT NULL DEFAULT '',
    favicon       TEXT NOT NULL DEFAULT '',
    og_image      TEXT NOT NULL DEFAULT '',
    default_lang  TEXT NOT NULL DEFAULT 'en',
    langs         TEXT[] NOT NULL DEFAULT '{en}',
    currency      TEXT NOT NULL DEFAULT 'EUR',
    -- what it sells: empty = everything in the shop
    package_ids          INT[] NOT NULL DEFAULT '{}',
    restream_package_ids INT[] NOT NULL DEFAULT '{}',
    category_ids         INT[] NOT NULL DEFAULT '{}',
    trial_package_ids    INT[] NOT NULL DEFAULT '{}', -- free trials offered here (empty = the panel's one)
    price_adjust_pct INT NOT NULL DEFAULT 0 CHECK (price_adjust_pct BETWEEN -50 AND 100), -- operator storefronts
    prices        JSONB NOT NULL DEFAULT '{}', -- reseller storefronts: {"<package id>": {"EUR": 1900}}
    pay_methods   TEXT[] NOT NULL DEFAULT '{}' CHECK (pay_methods <@ ARRAY['btcpay', 'manual']::TEXT[]),
    legal         JSONB NOT NULL DEFAULT '{}',
    support       JSONB NOT NULL DEFAULT '{}',
    seo           JSONB NOT NULL DEFAULT '{}',
    options       JSONB NOT NULL DEFAULT '{}',
    translations  JSONB NOT NULL DEFAULT '{}',
    audience      JSONB NOT NULL DEFAULT '{}', -- who the shop is for (wizard): {country, focus}
    distinct_check JSONB NOT NULL DEFAULT '{}', -- last distinctness check {score, passed, reasons, checked_at}
    copied_from   BIGINT REFERENCES storefronts (id) ON DELETE SET NULL,
    disabled_at   TIMESTAMPTZ, -- closed (its slot was taken back): kept 30 days
    disabled_by   BIGINT REFERENCES admins (id) ON DELETE SET NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at  TIMESTAMPTZ,
    CHECK (default_lang = ANY (langs)),
    CHECK (NOT is_default OR owner_id IS NULL)
);
CREATE UNIQUE INDEX storefronts_one_default ON storefronts ((true)) WHERE is_default;
CREATE INDEX storefronts_owner ON storefronts (owner_id) WHERE owner_id IS NOT NULL;

CREATE TABLE storefront_pages (
    id            BIGSERIAL PRIMARY KEY,
    storefront_id BIGINT NOT NULL REFERENCES storefronts (id) ON DELETE CASCADE,
    path          TEXT NOT NULL CHECK (path = '' OR path ~ '^[a-z0-9-]{1,40}$'),
    kind          TEXT NOT NULL CHECK (kind IN ('home', 'pricing', 'faq', 'devices', 'channels', 'contact', 'custom')),
    title         JSONB NOT NULL DEFAULT '{}',
    description   JSONB NOT NULL DEFAULT '{}',
    sections      JSONB NOT NULL DEFAULT '[]',
    enabled       BOOLEAN NOT NULL DEFAULT true,
    sort_order    INT NOT NULL DEFAULT 0,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (storefront_id, path)
);

CREATE TABLE storefront_assets (
    id            BIGSERIAL PRIMARY KEY,
    storefront_id BIGINT NOT NULL REFERENCES storefronts (id) ON DELETE CASCADE,
    path          TEXT NOT NULL UNIQUE, -- /sf/media/<storefront>/<sha>.<ext>
    kind          TEXT NOT NULL CHECK (kind IN ('logo', 'hero', 'section', 'og', 'favicon', 'post')),
    width         INT NOT NULL,
    height        INT NOT NULL,
    bytes         INT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Posts of a storefront: blog, news, offers, help articles.
CREATE TABLE storefront_posts (
    id            BIGSERIAL PRIMARY KEY,
    storefront_id BIGINT NOT NULL REFERENCES storefronts (id) ON DELETE CASCADE,
    kind          TEXT NOT NULL DEFAULT 'blog' CHECK (kind IN ('blog', 'news', 'offer', 'help')),
    slug          TEXT NOT NULL CHECK (slug ~ '^[a-z0-9-]{1,80}$'),
    lang          TEXT NOT NULL DEFAULT 'en',
    title         TEXT NOT NULL,
    summary       TEXT NOT NULL DEFAULT '',
    body          TEXT NOT NULL DEFAULT '', -- sanitised HTML
    cover         TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'published')),
    published_at  TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (storefront_id, kind, slug, lang)
);
CREATE INDEX storefront_posts_list ON storefront_posts (storefront_id, status, published_at DESC);

-- Reviews: only from customers with a paid order, asked by e-mail, shown after the owner's look.
CREATE TABLE storefront_reviews (
    id            BIGSERIAL PRIMARY KEY,
    storefront_id BIGINT NOT NULL REFERENCES storefronts (id) ON DELETE CASCADE,
    customer_id   BIGINT REFERENCES customers (id) ON DELETE SET NULL,
    order_id      BIGINT REFERENCES orders (id) ON DELETE SET NULL,
    token_hash    TEXT NOT NULL UNIQUE, -- the invitation link (sha256)
    stars         INT CHECK (stars BETWEEN 1 AND 5),
    name          TEXT NOT NULL DEFAULT '',
    body          TEXT NOT NULL DEFAULT '',
    lang          TEXT NOT NULL DEFAULT 'en',
    status        TEXT NOT NULL DEFAULT 'invited' CHECK (status IN ('invited', 'pending', 'published', 'hidden')),
    reply         TEXT NOT NULL DEFAULT '', -- the shop's answer
    invited_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    written_at    TIMESTAMPTZ,
    UNIQUE (storefront_id, order_id)
);
CREATE INDEX storefront_reviews_shown ON storefront_reviews (storefront_id, status, written_at DESC);

-- A/B tests of a section (the hero): the variants live in the section's data,
-- the counts here.
CREATE TABLE storefront_ab (
    storefront_id BIGINT NOT NULL REFERENCES storefronts (id) ON DELETE CASCADE,
    test          TEXT NOT NULL, -- section id
    variant       TEXT NOT NULL, -- a | b
    day           DATE NOT NULL DEFAULT current_date,
    views         INT NOT NULL DEFAULT 0,
    clicks        INT NOT NULL DEFAULT 0, -- the call to action
    orders        INT NOT NULL DEFAULT 0, -- paid orders of visitors who saw it
    PRIMARY KEY (storefront_id, test, variant, day)
);

-- Storefront slots: how many storefronts an account may run or hand down.
-- The operator's pool is the plan's allowance; it gives slots to resellers,
-- a super reseller passes some of its own on to its resellers.
CREATE TABLE storefront_slots (
    account_id  BIGINT PRIMARY KEY REFERENCES admins (id) ON DELETE CASCADE,
    slots       INT NOT NULL CHECK (slots >= 0),
    granted_by  BIGINT REFERENCES admins (id) ON DELETE SET NULL, -- NULL = the operator
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Domains: a row may belong to a storefront; one of them is its main address.
ALTER TABLE domains ADD COLUMN storefront_id BIGINT REFERENCES storefronts (id) ON DELETE SET NULL;
ALTER TABLE domains ADD COLUMN primary_host BOOLEAN NOT NULL DEFAULT false;
CREATE UNIQUE INDEX domains_storefront_primary ON domains (storefront_id) WHERE primary_host;

-- Where a customer signed up and where an order was made.
ALTER TABLE customers ADD COLUMN storefront_id BIGINT REFERENCES storefronts (id) ON DELETE SET NULL;
ALTER TABLE orders ADD COLUMN storefront_id BIGINT REFERENCES storefronts (id) ON DELETE SET NULL;
CREATE INDEX orders_storefront ON orders (storefront_id, created_at);
ALTER TABLE orders ADD COLUMN ab JSONB NOT NULL DEFAULT '{}'; -- {"<test>": "a"}: the variants the buyer saw
ALTER TABLE newsletters ADD COLUMN storefront_id BIGINT REFERENCES storefronts (id) ON DELETE SET NULL;

-- Prices in further currencies: {"USD": 1600, "GBP": 1300} (cents). price_cents
-- stays the price in the panel's base currency; a currency without a price is
-- filled from it with billing_config.fx. min_prices: the lowest price a
-- reseller may ask in its storefront, per currency ({} = no minimum).
ALTER TABLE packages ADD COLUMN prices JSONB NOT NULL DEFAULT '{}';
ALTER TABLE packages ADD COLUMN min_prices JSONB NOT NULL DEFAULT '{}';
ALTER TABLE restream_packages ADD COLUMN prices JSONB NOT NULL DEFAULT '{}';
-- fx: units of the currency per unit of the base currency {"USD": 1.08, "GBP": 0.86};
-- price_round: how converted prices are rounded (none | 00 | 49_99 | 90 | 99).
ALTER TABLE billing_config ADD COLUMN fx JSONB NOT NULL DEFAULT '{}';
ALTER TABLE billing_config ADD COLUMN price_round TEXT NOT NULL DEFAULT '99';

-- Coupons belong to their seller: the operator's (NULL) work in the operator's
-- storefronts, a reseller's in every storefront of that reseller. A fixed
-- amount is in a currency ('' = the base currency).
ALTER TABLE coupons ADD COLUMN owner_id BIGINT REFERENCES admins (id) ON DELETE CASCADE;
ALTER TABLE coupons ADD COLUMN currency TEXT NOT NULL DEFAULT '';
DROP INDEX IF EXISTS coupons_code;
CREATE UNIQUE INDEX coupons_owner_code ON coupons (COALESCE(owner_id, 0), code);

-- A reseller's storefront sells lines: its payment setup says so.
ALTER TABLE seller_billing ADD COLUMN shop_enabled BOOLEAN NOT NULL DEFAULT false;
