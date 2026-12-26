# IPTV OS Pay API, version 1 (draft)

What the panel needs from a Pay server. The hosted server and a self-hosted
one answer the same way; only the address differs. The server is in [`pay/`](../pay).
The panel never talks to Bitcart itself.

- Base: `https://<pay server>/v1`, JSON, `Authorization: Bearer <store key>`.
- A key belongs to one store. The panel owner and every reseller have a store,
  a key and wallets of their own.
- The store key (`ipk_`) creates and reads payments and manages webhooks. It
  cannot change wallets and cannot move money.
- The wallet key (`ipw_`) only changes wallets. Keep it in the merchant setup flow.
  Never enter it into the IPTV OS panel.
- Amounts are decimal strings (`"12.50"`), never numbers.
- Errors: `{"error":{"code":"bad_key","message":"..."}}` with a 4xx/5xx status.

| Call | What it does |
| --- | --- |
| `POST /pair` | No key. `{"code","name","currency"}` gives `{"store","key","wallet_key"}`. A code works once, for 24 hours. |
| `GET /store` | Name, currency, `paused`, connected `wallets`, `offered` coins. General store information. |
| `PUT /wallets` | Wallet key. `{"coin":"USDT","network":"tron","key":"T..."}`. One per coin and network. A private key or recovery phrase answers `secret_refused` and is not stored. |
| `DELETE /wallets/{coin}/{network}` | Wallet key. Open payments to the old wallet are still watched. |
| `POST /payments` | Opens a payment. 402 when the store is paused, 503 when no coin is ready. `Idempotency-Key` is required: the same key returns the same payment, the same key with another body answers 409. |
| `GET /payments/{id}` | The payment now. |
| `POST /webhooks` | `{"url","secret","events":["payment.updated"]}` gives `{"id"}`. |
| `DELETE /webhooks/{id}` | 204, or 404 when unknown. |

`POST /payments` takes `amount`, `currency`, `order_id`, `description`,
`redirect_url` and optionally `customer_email`. The legacy email field is
accepted for request compatibility and idempotency only. It is not forwarded
to Bitcart and does not enable notifications. Only the authenticated store
owner can request buyer mail in the console.

A payment:

```json
{
  "id": "pay_1", "status": "pending", "checkout_url": "https://pay.example.com/i/1",
  "order_id": "REF1", "amount": "12.50", "paid_amount": "0.00", "currency": "EUR"
}
```

| Pay status | Bitcart status | Panel status |
| --- | --- | --- |
| `pending` | `pending` | New |
| `confirming` | `paid`, `unconfirmed`, `confirmed` | Processing |
| `paid` | `complete` | Settled (PaidOver when `paid_amount` > `amount`) |
| `expired` | `expired` | Expired (PaidPartial when `paid_amount` > 0) |
| `failed` | `invalid`, `refunded` | Invalid |

An upstream refund cannot authorize new fulfillment. This mapping does not reverse earlier delivery or send funds. A merchant’s manual refund log is independent of the upstream invoice status.

`paid_amount` is in the payment's currency, at the rate fixed when it was opened.

## Webhook

`POST` to the panel with `{"type":"payment.updated","payment_id":"pay_1"}` and

    IPTVOS-Pay-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, t + "." + body)>

The panel refuses calls older than 5 minutes. The body carries no status on
purpose: the panel always reads the payment back before it delivers anything.
Failed deliveries are repeated. The panel also asks every minute, so a lost
webhook only delays an order.

## Retiring BTCPay

1. 11Pay starts disabled. The operator and each seller can verify their own
   store and explicitly enable payments. A store can still offer BTCPay or
   manual payment. Check each storefront's allowed methods and currency.
2. The order keeps its original method. For 11Pay the order also references
   the original connection. Turning off new orders does not migrate, cancel
   or settle outstanding invoices. Keep credentials valid until settlement.
3. Do not retire BTCPay before the panel has been accepted and pending
   BTCPay orders have been reconciled. Preserve historical order data.

### Panel setup

Use the public HTTPS API origin without `/v1`. In **11Pay**, enter the
`ipk_` payment credential and select **Verify and connect**. Prefer a
dedicated named credential with the Panel scope. Confirm the store name
and ID before selecting **Enable 11Pay**. A pairing code initializes
a new store through `POST /v1/pair`. It cannot authenticate panel calls.

### Application consent

`POST /v1/applications/exchange` is a server-to-server JSON operation.
Authenticate with the registered application's bearer credential. Submit
one `code` from the owner's approval screen in the body. Never use query
parameters. A successful response contains `key`, `store`, `scope` and
`expires` (UTC). Use the returned payment credential only on the backend.
A code expires after ten minutes and is invalid after the first exchange.
If the response is lost, the owner must revoke and reconnect. Invalid
credentials and expired or reused codes return 401. Disabled deployments
return 404.

The `read` scope permits GET of the store and known payments. The `invoice`
scope also permits payment creation. Payment idempotency is scoped to the
application within the store. App access never covers wallet or webhook
management. Grants expire at most 90 days after owner approval.

### OAuth authorization code

Only confidential server applications with a registered callback use this
flow. Manual applications continue to use `/v1/applications/exchange`.
Both `Applications` and `MerchantAPI` must be enabled. Only expose the
required paths through a trusted HTTPS proxy. Disable query, body and
authorization header logging, including at the return endpoint.

1. Register one exact HTTPS callback on the verified website origin.
   Use a dedicated handler with a nonempty path (up to 512 characters
   including origin). Use letters, digits, hyphens and underscores, with
   optional dot-separated components. No port, query, fragment, encoded
   characters, wildcard, open redirect or third-party script is allowed.
2. Create an unpredictable single-use `state` and a fresh PKCE verifier
   on the backend. Store both with the initiating session and expected
   issuer. Use 32 random bytes encoded as unpadded base64url for each.
   Send the browser to `GET /console/authorize` on the console origin.
   Supply each of these query parameters exactly once.

   | Parameter | Value |
   | --- | --- |
   | `response_type` | `code` |
   | `client_id` | Registered client ID |
   | `redirect_uri` | Exact registered URL |
   | `scope` | `read` or `invoice` within the registered limit |
   | `state` | 22–128 base64url characters without padding |
   | `code_challenge_method` | `S256` |
   | `code_challenge` | Unpadded base64url of the SHA-256 digest of the ASCII verifier |

3. The store owner selects a store and reviews the requested permission.
   Approval requires fresh authentication. The return query contains
   `state`, `iss` (console origin) and either `code` or `error=access_denied`.
   Verify the session, single-use state and exact expected issuer before
   processing either result. Reject duplicate fields. Clear the query with
   a redirect to a clean local URL. Invalid requests stay on 11Pay.
4. Within two minutes, send `POST /v1/oauth/token` to the configured API
   origin with HTTP Basic authentication (client ID and the complete
   application credential). Use `application/x-www-form-urlencoded` with
   `grant_type=authorization_code`, `code`, `redirect_uri` and `code_verifier`.
   The verifier contains 43–128 unreserved ASCII characters. The response
   contains `access_token`, `token_type` (`Bearer`), `scope`, `store` and
   `expires_in` in seconds. Bind the grant to the returned store. Keep it
   server-side. There is no refresh token. Repeating a successful exchange
   with the same client, code and verifier invalidates the issued grant.
   If delivery is uncertain, revoke in Applications and start over.
5. To disconnect, send `POST /v1/oauth/revoke` with the same client
   authentication and form encoding, including `token` and optionally
   `token_type_hint=access_token`. An unknown or already revoked token
   returns the same empty 200 response. The owner can also revoke in
   Applications. Invalid client authentication returns 401, invalid forms
   or grants return 400, and disabled endpoints return 404.

### Wallet rotation policy

With the optional console policy `WalletRotation` enabled, `PUT /wallets`
only adds an unused network or repeats an identical binding. Replacement
and `DELETE /wallets/{coin}/{network}` return 422. Owners change a BTC or LTC
account in Wallets after all store invoices close. During a pending switch,
new payments and wallet writes return 409 (`wallet_pending`). Existing
payment lookups and matching payment retries remain available. Do not
change Bitcart bindings outside 11Pay.

### Panel connection check

`GET /v1/panel/store` requires a payment key or a named panel grant. Read,
invoice-only and wallet credentials cannot use it. The response contains
only `id`, `name` and `ready`. Readiness requires an active store with a
receiving wallet and no incomplete wallet change. This read creates no
invoice, subscription or webhook and does not verify chain synchronization.

`POST /v1/panel/check-webhook` has the same scope. Send `id` and `url`
for the registered callback. The only response field, `matches`, is true
for that store's exact URL and ID on the default event route. This does
not send a test event. It checks registration, not delivery or connectivity.
The panel re-reads the payment before applying any balance change.

### Hosted store access

On a hosted gateway, an inactive subscription sets `ready` to false on
the connection check. New payments require an active term. HTTP 402
`subscription_required` means the store owner must activate or renew from
**Subscription** in the gateway console. An operator pause is independent.
Do not switch providers on existing orders or retry checkout under a
different order ID. Replaying an already issued payment with the original
idempotency key still returns that payment. A panel payment key cannot
purchase time, resolve a dispute or change a subscription. Self-hosted
gateways have no subscription requirement by default.
