-- BTCPay Server is no longer a payment method (2.0.2): crypto is taken by
-- 11Pay, everything else by manual payment. The connections and their
-- sealed keys go, the orders stay: a paid one keeps method 'btcpay' in the
-- history, an open one waits until the seller confirms or cancels it.
DROP VIEW IF EXISTS btcpay_transition;
ALTER TABLE billing_config DROP COLUMN IF EXISTS btcpay_paused,
    DROP COLUMN IF EXISTS server_url, DROP COLUMN IF EXISTS store_id, DROP COLUMN IF EXISTS api_key_enc,
    DROP COLUMN IF EXISTS webhook_id, DROP COLUMN IF EXISTS webhook_secret_enc;
ALTER TABLE seller_billing
    DROP COLUMN IF EXISTS server_url, DROP COLUMN IF EXISTS store_id, DROP COLUMN IF EXISTS api_key_enc,
    DROP COLUMN IF EXISTS webhook_id, DROP COLUMN IF EXISTS webhook_secret_enc;

-- A storefront that took BTCPay takes 11Pay instead. It is not emptied: an
-- empty list means every method, and would show bank details in a shop that
-- was set to crypto only.
UPDATE storefronts SET pay_methods = CASE WHEN '11pay' = ANY(pay_methods)
        THEN array_remove(pay_methods, 'btcpay') ELSE array_replace(pay_methods, 'btcpay', '11pay') END
 WHERE 'btcpay' = ANY(pay_methods);
ALTER TABLE storefronts DROP CONSTRAINT storefronts_pay_methods_check,
    ADD CONSTRAINT storefronts_pay_methods_check CHECK (pay_methods <@ ARRAY['manual','11pay']::TEXT[]);

-- A storefront of the operator set to a currency without a rate sells in the
-- main currency. It keeps doing so once that currency gets a rate (below).
UPDATE storefronts f SET currency = COALESCE(NULLIF(b.currency, ''), 'EUR') FROM billing_config b
 WHERE b.id = 1 AND f.owner_id IS NULL AND f.currency <> COALESCE(NULLIF(b.currency, ''), 'EUR')
   AND COALESCE((b.fx->>f.currency)::numeric, 0) <= 0
   AND COALESCE(b.fx_live->'currencies', '{}') = '{}';

-- Exchange rates come from Frankfurter by themselves. A panel whose
-- currencies were never set up gets them automatic; typed rates and
-- currencies already live stay as they are.
UPDATE billing_config SET fx_live = jsonb_build_object('currencies',
        (SELECT jsonb_object_agg(c, jsonb_build_object('live', true, 'markup_pct', 0))
           FROM unnest(ARRAY['EUR','USD','GBP','CAD','AUD','CHF','TRY']) c WHERE c <> billing_config.currency))
 WHERE fx = '{}' AND COALESCE(fx_live->'currencies', '{}') = '{}'
   AND currency = ANY(ARRAY['EUR','USD','GBP','CAD','AUD','CHF','TRY']);
