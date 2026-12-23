-- The shop of before becomes the default storefront: same texts, options,
-- colour and address; "/" keeps opening the React shop there (landing 'spa')
-- until the operator switches it to the rendered pages.
-- Only a panel that had a shop gets it (the shop switched on, customers,
-- orders or a shop domain): a new panel starts without a storefront, its
-- owner creates the first one (IPT-126), and "/" opens the React shop.

INSERT INTO storefronts (slug, name, status, is_default, landing, theme_id, tokens, logo, default_lang, langs, currency,
                         legal, options, translations, published_at)
SELECT 'default',
       left(COALESCE(NULLIF(btrim((SELECT value FROM settings WHERE key = 'server_name')), ''), 'IPTVOS'), 60),
       'published', true, 'spa', 'cinema',
       CASE WHEN COALESCE(bc.shop_color, '') ~ '^#[0-9a-fA-F]{6}$' THEN jsonb_build_object('primary', bc.shop_color) ELSE '{}'::jsonb END,
       COALESCE((SELECT value FROM settings WHERE key = 'server_logo'), ''),
       'en', ARRAY['en', 'de', 'tr', 'es', 'fr'],
       COALESCE(NULLIF(bc.currency, ''), 'EUR'),
       COALESCE(bc.shop_options -> 'legal', '{}'::jsonb),
       COALESCE(bc.shop_options, '{}'::jsonb) - 'legal',
       jsonb_strip_nulls(jsonb_build_object('en', jsonb_build_object(
           'headline', NULLIF(bc.shop_headline, ''), 'subline', NULLIF(bc.shop_subline, ''),
           'trust', NULLIF(bc.shop_trust, ''), 'faq', CASE WHEN jsonb_array_length(COALESCE(bc.shop_faq, '[]'::jsonb)) > 0 THEN bc.shop_faq END)))
         || COALESCE(bc.shop_translations, '{}'::jsonb),
       now()
FROM billing_config bc
WHERE bc.id = 1 AND NOT EXISTS (SELECT 1 FROM storefronts WHERE is_default)
  AND (bc.shop_enabled OR EXISTS (SELECT 1 FROM customers) OR EXISTS (SELECT 1 FROM orders)
       OR EXISTS (SELECT 1 FROM domains WHERE 'shop' = ANY (roles)));

-- The shop's own domains belong to it; the first is its main address.
UPDATE domains SET storefront_id = (SELECT id FROM storefronts WHERE is_default)
 WHERE 'shop' = ANY (roles) AND storefront_id IS NULL;
UPDATE domains d SET primary_host = true
 WHERE d.storefront_id IS NOT NULL
   AND d.id = (SELECT min(x.id) FROM domains x WHERE x.storefront_id = d.storefront_id AND x.enabled)
   AND NOT EXISTS (SELECT 1 FROM domains y WHERE y.storefront_id = d.storefront_id AND y.primary_host);

-- Everything so far was bought in that shop.
UPDATE customers SET storefront_id = (SELECT id FROM storefronts WHERE is_default) WHERE storefront_id IS NULL;
UPDATE orders SET storefront_id = (SELECT id FROM storefronts WHERE is_default)
 WHERE storefront_id IS NULL AND kind IN ('line', 'renew') AND NOT by_seller;
