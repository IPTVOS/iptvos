-- Reseller API v1: the scopes of the WHMCS module's setup and sign-in (IPT-404).

-- storefront:write (PUT /api/v1/storefront/external-urls): a full key of
-- before could already change storefronts with account:admin, so it keeps
-- that. panel:login (POST /api/v1/sso) is new and only given by choice.
UPDATE api_keys SET scopes = scopes || ARRAY['storefront:write']
 WHERE scopes @> ARRAY['lines:read', 'lines:write', 'packages:read', 'credits:read', 'account:read', 'account:admin']
   AND NOT scopes @> ARRAY['storefront:write'];
