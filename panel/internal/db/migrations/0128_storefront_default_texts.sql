-- The default storefront (the shop of before) is now edited like every other
-- storefront: its texts, colour, options and legal links live in its own row.
-- Until now they were read from Shop & Payment (billing_config); take over
-- what is there today, so nothing changes for the visitors.

UPDATE storefronts f SET
    tokens = CASE WHEN COALESCE(bc.shop_color, '') ~ '^#[0-9a-fA-F]{6}$'
                  THEN f.tokens || jsonb_build_object('primary', bc.shop_color)
                  ELSE f.tokens - 'primary' END,
    legal = f.legal || COALESCE(bc.shop_options -> 'legal', '{}'::jsonb),
    options = COALESCE(bc.shop_options, '{}'::jsonb) - 'legal'
              || jsonb_build_object('order_via', COALESCE(f.options -> 'order_via', '{}'::jsonb))
              || jsonb_build_object('reviews', COALESCE(f.options -> 'reviews', 'false'::jsonb)),
    translations = jsonb_strip_nulls(jsonb_build_object('en', jsonb_build_object(
                       'headline', NULLIF(bc.shop_headline, ''), 'subline', NULLIF(bc.shop_subline, ''),
                       'trust', NULLIF(bc.shop_trust, ''),
                       'faq', CASE WHEN jsonb_array_length(COALESCE(bc.shop_faq, '[]'::jsonb)) > 0 THEN bc.shop_faq END)))
                   || COALESCE(bc.shop_translations, '{}'::jsonb),
    updated_at = now()
FROM billing_config bc
WHERE bc.id = 1 AND f.is_default;
