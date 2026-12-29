# IPTV OS Pay

Crypto payments straight into the seller's own wallet. IPTV OS Pay is a small
service in front of an **unmodified** [Bitcart](https://github.com/bitcart/bitcart),
installed as a Bitcart Docker plugin.

- Nobody else holds the money: only public keys and receiving addresses are
  stored. Private keys and recovery phrases are refused.
- Every seller has a store of their own: the panel owner, and each reseller.
- The operator console uses BTC and LTC. The API also has mappings for
  TRX, ETH, BNB and tokens. Keep those disabled pending payment validation.

## Install

A fresh Linux server (2 GB memory, at least 15,000 MiB free on /var after OS installation), not the one the panel runs on,
and one DNS record: `*.pay.example.com  A  <server address>`.

    git clone https://github.com/IPTVOS/iptvos && cd iptvos
    sudo pay/deploy/install.sh --domain pay.example.com --email you@example.com --coins btc,ltc

New installations default to `btc,ltc`, the mainnet console configuration.
Use the same network on every update, including `--testnet` on test servers.
Omit `--coins` when updating to keep the installed list. A different list
or a network mismatch stops the update before it replaces the plugin.
If the generated configuration is missing or ambiguous, restore the matching
component from backup first. A routine update cannot migrate payment networks.
Extra daemon observations do not require enabling those coins in the gateway.

The installer ends with an address and a one-time store provisioning code. `--testnet` uses test
coins (Bitcoin and Litecoin only). [`deploy/cloud-init.yaml`](deploy/cloud-init.yaml)
does the same at a hosting provider without logging in.

For a test deployment before release, check out the `iptvos-pay-gateway`
branch and run the installer from that checkout with `--testnet`. Keep
the Bitcart registration endpoint inaccessible from the internet until the
initial administrator has been created and registration has been disabled.
Repeat the testnet flag on every test installation and update.

## Look after it

`GET /healthz` checks the Pay process. Run `/iptvos-pay ready` inside the
Pay container to verify authenticated store access as well. Setup waits
for this check before issuing a pairing code. Updates do not issue codes.
This check does not verify external DNS, certificates or blockchain access.

The container runs as UID 1000 to match Bitcart's plugin directory owner.
Keep the data directory private (0700). After a restore, verify ownership
and run the readiness check before reopening access. For a detached,
pinned Bitcart Docker checkout use `./update.sh --skip-git-pull` to refresh
images at the current revision.

The Pay plugin sets the backend and worker log level to WARNING unless a
stricter level is configured. Keep access to the deployment and its backups
restricted to operators.

| | |
| --- | --- |
| Update Bitcart | `cd /opt/iptvos-pay/bitcart-docker && ./update.sh` |
| Update IPTV OS Pay | `git pull`, then run `install.sh` again with the same options |
| Back up | `cd /opt/iptvos-pay/bitcart-docker && ./backup.sh` (includes IPTV OS Pay) |
| Code for another store | `iptvos-pay pair "name"` in the container; `install.sh` prints the full command |
| Lost wallet key | `iptvos-pay wallet-key <store id>` in the container |

The API is in [`docs/iptvos-pay-api.md`](../docs/iptvos-pay-api.md).

## Licence

MIT, see [LICENSE](LICENSE). It covers this folder. The rest of the repository
keeps its own licence, and the IPTV OS name and logo are not part of either.

## Checkout branding

When a store connects its first receiving wallet, Pay sends Bitcart a
public 11Pay logo URL. Bitcart still hosts the invoice, renders payment
methods and handles the payment. Checkout links and refund paths are
unchanged. No existing store is rewritten on upgrade.

Under **Store settings → Checkout & branding**, choose **11Pay**,
**My own logo** or **Bitcart**. A custom logo must have a public HTTPS
URL. Use a static image URL without credentials. Buyers' browsers will
request it from that host. The preview never requests an external image.
**Use a logo for dark backgrounds** chooses the logo background. Buyers
control their checkout theme. Save to send the selection to Bitcart.

The installer sets `PAY_PUBLIC_ORIGIN` to the HTTPS API origin. A manual
installation can use the console's configured HTTPS origin instead.
If neither is set, new stores keep Bitcart's native branding. Publish
`/console/brand/11pay.svg` and `/console/brand/11pay-dark.svg` on the
chosen origin without a login challenge, even when the console is off.
Check both routes from the buyer network. These paths serve static
artwork only. After an origin change, save the store settings again to
replace the old logo address in Bitcart.

## Console look

People choose **Light**, **Dark** or **Auto** at the bottom of the menu or on
the sign-in page. Auto follows the device and is the default. The choice
stays in that browser (`console/theme.js`). Buyer pages are always light. Colours, sizes and spacing are variables at the top of
`console/ui.css`. Pages use the shared components in `console/ui.js`, so
change those before adding a new style to one page.

The console serves its own Geist and Geist Mono fonts and loads nothing
from other hosts. Both fonts are under the SIL Open Font License 1.1 in
`console/fonts/OFL.txt`. Bitcart's own checkout keeps its own look.

## Optional testnet console

Testnet installs can serve an operator and merchant console at `/console/` on the HTTPS Pay API host. The console is off unless both `PAY_TESTNET=true` and a local `/data/console.json` are present. The latter is an object with `Origin` (exact HTTPS origin, no trailing slash) and `Users` (array). Each entry has a unique `Name`, a unique `Digest` and a `Role`. Use `admin` without a store or `merchant` with an existing Pay store ID in `Store`.

Provision each account offline with a different 32-byte random access code encoded as unpadded base64url. Digest is the lowercase SHA-256 hex digest of that encoded string. Never use a human password, a wallet key or a Pay API key. Restrict the configuration file to the Pay service user. Restart Pay after provisioning or revoking accounts. All sessions end at restart or after eight hours.

Operators can review stores and invoices and pause or resume new payments. Merchants can add a testnet watch-only wallet for an unused network, create invoices, copy checkout links and query Bitcart. The console only supports BTC and LTC testnet. Use a dedicated test wallet you control. Wallet replacement is off by default. Withdrawals and public signup are disabled in testnet. Email recovery requires separate provisioning. The latest 500 invoices are searchable. Older journal entries may lack dates and amounts. Open an invoice for current data. A status returned by Bitcart is not independent proof of an on-chain payment.

## Private mainnet pilot

A live console is opt-in. Set `PAY_TESTNET=false`, configure BTC and LTC
only, keep private webhooks off and use an HTTPS checkout URL. A live
installation reads only `/data/console-mainnet.json`. In addition to
`Origin` and `Users` as above, set `Network` to `mainnet`. Never reuse a
test account, access code, data volume or wallet on a live deployment.
Confirm both upstream daemons are connected and synchronized on mainnet
before admitting users. Limit public access to the console and the
endpoints required by checkout. Keep registration and administrative
endpoints private.

For owner setup, enable `AllowSetup` and assign the merchant a unique,
unused `Store` ID (the prefix `st` and 16 random lowercase hex digits).
Never assign an existing store unless the user is its authorized owner.
The merchant chooses a store name and invoice currency (EUR or USD)
once. Bitcart creates its store on first wallet connection. The browser
receives no API credentials. Use separate administrator credentials.

Use a fresh, dedicated receiving account for each coin. Check the coin,
network and extended public key before connecting. This reveals address
history. Verify the checkout address in the receiving wallet before
sending or sharing a payment link. Real transfers incur network fees.
Treat status as Bitcart's report and verify receipt independently.

### Console sign-in and access

Use the provisioned name and access code for first sign-in. Open **Account**
and set a password of at least 12 characters. This retires the provisioning
code and ends other sessions. To enable optional TOTP, scan the QR code
with your authenticator, confirm it and store the single-use recovery codes
offline. Keep the service admin key and journal together in protected backups.
Changing the service key without migrating the enrolled factors prevents
verification. Issue a fresh provisioning code for a reassigned identity.
Do not restore an old configuration or downgrade to a code-only build after
enrollment. That can restore obsolete sign-in credentials.

After setting a password, use **Account** to enroll a discoverable passkey.
Passkey sign-in requires user verification at the configured HTTPS origin.
With TOTP enabled the password route still requires the second factor.
Keep a recovery code offline. Passkey enrollment and removal require the
current password and any configured second factor.

**Users** lets operators invite store owners when mainnet setup is enabled.
**Team** lets the owner of the selected store invite viewers and cashiers.
Viewers read invoice history and reports. Cashiers can also issue invoices.
Neither role can manage wallets or access another store. Send the one-use
invitation through a private channel. It expires after 24 hours. Platform
and store suspensions are independent. Role changes end all sessions.
Suspending an owner login does not pause a store or revoke API access.

#### Optional account mail

Supply a private file named `account-mail.json` in the service data
directory, readable only by the service user (0600). Restart after provisioning.
It accepts the JSON fields `Host`, `Port` (465 for TLS or 587 for STARTTLS),
`User`, `Password`, `From` (bare address) and `Registration` (default false).
Use a dedicated SMTP account. Keep this file out of source control and logs.
This transport is separate from seller SMTP. Without it, email features stay off.
Registration also requires mainnet console setup to be explicitly enabled.

Verification and recovery links expire in 20 minutes. Password recovery
preserves the authenticator, removes passkeys and signs out every session.
Review store API access separately. Payment updates are opt-in for owners
with verified addresses and cover their direct child stores. Changing an
address turns these alerts off. Delivery retries use an encrypted local
outbox and recheck the recipient before each attempt. Allow for duplicate
delivery after a crash or an ambiguous SMTP response.

These accounts belong to 11Pay. A console admin can inspect all 11Pay stores
and invoices in this instance. A merchant only sees their assigned store and
its direct children. Store creation requires AllowSetup, with MaxStores
defaulting to one. MerchantAPI and SMTPHosts are explicit opt-ins.
Refunds record a manual transfer made by the
merchant in their own wallet. Recording a transaction ID does not send funds
or establish that a transfer was confirmed.

### Optional buyer email

Buyer mail is off by default. Set `BuyerMail` in the console configuration
only for deployments authorized to send transactional mail. Allow specific
DNS names in `SMTPHosts`. Under **Email server**, the store owner connects
a dedicated account on TLS port 465 or STARTTLS port 587 and chooses
**Manage delivery**. Saving requires a password and any enabled second factor.
Credentials stay in Bitcart and are read in memory before sending. Delivery
requires matching host, sender and port and a public destination. There is no
fallback to platform SMTP.

Use **Templates** to preview sample data and save the text used at send time.
Enter a consenting buyer's email on a new console invoice. A blank address
skips all messages. API credentials, team members and buyer links cannot
request mail. The address is encrypted in the payment journal with a key
derived from the gateway admin key. Protect backups accordingly. Changing
the recipient requires a new reference. The gateway does not populate
Bitcart's public invoice email field.

The worker checks pending invoices, completed payments and manually recorded
refund transfers. A refund notice reports the seller's entry, not blockchain
confirmation. Editing delivery preferences or SMTP stops pending messages
under the previous settings. An SMTP change disables delivery. There are up
to three attempts per store per sweep (20-second timer, four stores in
parallel). Each event expires after 24 hours. Transient errors retry after
1, 2, 4 and 8 minutes. A permanent SMTP rejection is final. **Accepted**
means the SMTP server accepted the message. **Check delivery** requires
manual verification after a lost acknowledgment or interruption. The last
50 attempts appear under **Email server** without recipient details.

### Merchant operations

**Products → New invoice** applies one optional percentage discount.
The merchant selects it before sharing the checkout link. Codes are store
specific and can be restricted to one product, disabled or given a last
valid UTC date. The server verifies the final amount with decimal arithmetic,
rounds half up to cents and keeps the sale terms with the invoice.
Editing the catalog does not reprice a committed order.

**Payment review** highlights partial, excess, failed and upstream-refunded
payments. **Transactions** lists transaction IDs reported for invoices,
not general wallet history. Details are retrieved on demand and update
the local record. A changed payment can queue a signed webhook.
A Bitcart refund maps to failed for fulfillment. It never authorizes a
new delivery. Existing settled orders still require manual reconciliation.
After upgrading, use **Reports → Recheck paid** for up to ten recent paid
invoices and inspect older invoices individually. Logs and reports use the
latest 150 activity entries and 500 invoices respectively.

**Exchange rates** uses the assigned Bitcart store. **Wallets** queries
individual connected wallets. A provider can return zero on a wallet error.
Check your receiving wallet independently. **Store settings** supports
1–10 confirmations, recommended fee display and automatic redirect.
**Email server → Test connection** calls Bitcart's SMTP ping on the saved
approved host. It does not send a message. **Webhook deliveries** shows
attempt numbers and HTTP statuses without storing response bodies.

### Invoice history

Reports reads local invoice records across the selected store, or all stores
for an operator. Both date boundaries are inclusive UTC dates. Leave both
empty to include undated legacy entries. Filter by order, invoice or transaction
ID. Totals cover all matching records. They exclude known Bitcart refunds and
do not subtract fees or manually recorded refunds. CSV distinguishes these
two refund types. Reapply filters if the underlying records change while
paging or exporting. Search does not refresh Bitcart or trigger webhooks.

### Catalog and private buyer links

Owners can set a category and total inventory for a product. Blank is unlimited.
Invoices allocate the requested units, including earlier sales, across all
statuses. Automatic release requires expiry, zero paid, no payment exception
and no recorded transaction. Review late payments and returns manually.
Prices use the unit price times quantity and the applicable percentage, rounded
once to two decimal places. Historical sales retain their original terms.

Use **Products → Buyer link** for an individual order. Share the link once
through a trusted private channel. A holder can enter a discount code and
confirm the total before moving to Bitcart Checkout. A link expires in 24 hours,
has no inventory guarantee until invoice creation, and cannot create a second
invoice. Revoke unused links under **Payment links**. Saving a product invalidates
unclaimed links for it. Revocation never cancels an existing invoice.
Exports support up to 50,000 matching rows per request. Narrow the date range
for larger exports. Order records and their idempotency indexes are now written
in a single journal entry. Always use a backup made with the target version
before downgrading.

### Named integrations

With MerchantAPI enabled and a password configured, use **Developers** to
issue separate credentials for up to 20 applications. Choose 1–365 days.
Read permits store metadata and invoice reads. Invoice also creates invoices.
Panel additionally manages all store webhooks. Named keys omit wallet public
keys from store metadata. No payment credential can change wallets.
Revocation and expiry stop subsequent requests. Existing registered webhooks
keep delivering until removed. Review them separately. Rotating the original
store payment key does not rotate named credentials.

For an IPTV OS panel, **Developers** has the card **Connect your IPTV OS
panel**. It shows the API address and **Create panel key** opens the same
dialog with panel access and 365 days. The key is shown once.

The buyer page shows a QR code of the receiving address. It holds the address
only, no amount and no network, so the buyer still checks both.

### Notification filters

Configure account email in Account and choose the notification filter when
adding a signed webhook in Developers. Existing subscriptions still receive
all changes. The paid filter selects paid invoices. Final selects paid,
expired or failed invoices. Review selects exceptions, failures and refunds.
Webhook payloads remain payment.updated with a payment ID. Fetch the
invoice for current status before processing an order.

### Manual refunds

From a paid invoice record a refund request. Open it in **Refunds** and
select **Request address**. Privately share the 24-hour link with the buyer.
The buyer can submit a lowercase native SegWit v0 or v1 receiving address once.
Verify the buyer, amount, receiving address and network independently before
using your own wallet. The link alone is not proof of identity. No payout
is submitted by 11Pay. A reported transaction ID is a merchant record.

Revoke the link to correct a mistake. The active request clears the encrypted
address on revocation, recording a transfer, expiry or closure during cleanup.
Old journal records and backups can retain encrypted copies. Protect them
with the same controls as the service secrets. An expired link must be reissued.

### Store exchange rates

**Exchange rates** shows the current BTC and LTC prices of CoinGecko, Kraken and
Coinbase in EUR and USD, with their distance from the source in use. The owner
can price new invoices with CoinGecko or Kraken, for each coin. Bitcart's own
default is CoinGecko, so a store without rules is shown with it. Coinbase is for
comparison only. The gateway fetches these prices itself, at most once a minute,
from `api.coingecko.com`, `api.kraken.com` and `api.coinbase.com`. They never
price an invoice: Bitcart does that with the rules of the store.

To change a source, the console checks the active revision and requires password and any
enabled second factor. It sends a generated rule string to Bitcart's rate
endpoint, reads it back, then requests quotes again. Existing custom rules
remain read-only. The active processor must support the selected sources.
A saved profile does not guarantee a quote. Check availability before selling.

### Point of sale

Owners and cashiers can add up to 20 different products to one basket.
Choose 1–999 units per line, subject to available stock. Choose an eligible
discount for each product. A basket can include one product with a download.
Use **Review sale** to check the store, line totals and amount before
**Create invoice**. Bitcart receives one invoice for the sum of the rounded
lines. The original names, unit prices, quantities and discounts remain in
11Pay under **Invoices**, even after catalog changes. Reports can search
those names, categories and discount codes. CSV keeps one row per invoice.

**Quick sale** opens the single-product form. **Custom amount** creates
a separate invoice. Neither mode adds a charge to the current basket.
Unsubmitted items stay in this tab until a store change, logout or reload.

If a response is lost, check the previous sale before creating another.
Use **View invoice** if the invoice exists. Use **Recover** under
**Interrupted sales** to retry the original request. Reserved stock stays
unavailable while the result is unknown. Recovery uses the original
reference and prices. Only an owner can recover a sale with a buyer email.
The address stays encrypted and is never displayed during recovery.
Unpaid expiry releases inventory. Partial payments and refunds require
manual review.

The register can reopen the ten most recent pending or confirming invoices
in the workspace. The QR image is generated locally from the HTTPS checkout
link. It opens a web page, not a wallet address. Check the host before sharing.
The dialog checks Bitcart every eight seconds while visible and offers a
manual refresh. Only pending invoices without an exception show the code.
Confirming, expired, failed, refunded and review states are not proof of
payment. This view does not authorize fulfillment or enable anonymous
Bitcart invoice creation.

### Check a restored gateway copy offline

Extract a trusted archive into an isolated directory. Keep the original
untouched. Use the corresponding image with no network and a read-only
mount of the extracted gateway data. Never start the server on the copy.

```sh
docker run --rm --network=none --read-only --cap-drop=ALL \
  -v "$RESTORED_DATA:/data:ro" "$PAY_IMAGE" verify-backup > audit.tmp &&
  mv audit.tmp backup-audit.json
```

The command opens existing files only. It checks the journal's complete
lines, store and payment references, available console/mail configuration
and decryption of stored buyer contacts, claim destinations, queued account
mail and second factors. A locked snapshot, missing required files, unsafe
file modes and invalid references fail the check. Success prints UTC time
and aggregate counts only. Compare these against the source inventory.
Zero encrypted records means that key correspondence was not tested.
A complete-line truncation or missing optional files may be undetectable
without a trusted source inventory.

An operator can install the report as `backup-audit.json` in the gateway
data directory to display it under **Backups**. This imported summary is
separate from operator restore attestations. It does not verify archive
authenticity, off-site retention, PostgreSQL, external service credentials,
proxy rules or end-to-end recovery. Verify those independently on an
isolated recovery host before any production restore.

### Scheduled backup status

**Backups** shows an optional operator report. Mount a dedicated directory
read-only at `/run/11pay-backup` or set `PAY_BACKUP_STATUS_DIR`. The host
worker replaces `status.json` atomically. The console has no job controls,
repository address or storage credentials. Mount the directory so file
replacement is visible. The gateway never needs access to the Docker socket.

The report contains only `target` (`local`, `s3` or `unset` during setup),
`state` (`running`, `failed`, `verified`), `phase`, and RFC 3339 timestamps
`started`, `updated` and `lastVerified`. An absent prior success uses JSON
null. Phases are `setup`, `capture`, `database`, `gateway`, `upload`,
`restore`, `compare` and `complete`. The last successful check is host-wide
and may refer to an earlier destination. A running job older than two hours
or a report older than 36 hours appears overdue. Missing and invalid
reports have separate warnings.

Verified means the operator reports that the gateway files and PostgreSQL
dump matched a read-back of the stored snapshot. It says nothing about
replication, retention or the ability to start a complete installation.
Test database recovery separately. The host configures the schedule.

### Compare two offline gateway copies

Keep a trusted, stopped source snapshot from the same backup point. Restore
the archive into a separate empty volume. Do not start either copy before
comparison. Startup compacts the journal and changes its bytes. Do not use
a running gateway as the source. Supply the archive creation time in RFC
3339 format from a trusted inventory. It is operator input.

```sh
umask 077
report=$(mktemp) || exit 1
status=0
docker run --rm --network=none --read-only --cap-drop=ALL \
  --mount "type=bind,src=$SOURCE_DATA,dst=/source,readonly" \
  --mount "type=bind,src=$RESTORED_DATA,dst=/data,readonly" \
  "$PAY_IMAGE" compare-backup "$ARCHIVE_TIME" > "$report" || status=$?
printf 'Comparison exit %s, report file %s\n' "$status" "$report"
```

The two paths must be independent. The command reads existing files only.
It validates each snapshot, then compares the file inventory and contents
of the journal, gateway credentials, optional console and mail settings and
all `asset-` files. Runtime locks, health snapshots and operator reports
are excluded. Matching counts can hide changed file contents. Only a
`matched` result exits successfully. A nonzero status can also produce a
report for a failed comparison. Preserve such reports for investigation.
A missing or empty report never indicates success.

To add the result to **Backups**, copy the original JSON through a trusted
channel to the host. Use the gateway data volume for this reporting step.
The import stores counts, timestamps and status. No filenames, file hashes,
account identifiers or credential values are included. Reports are
operator-provided and carry no proof of origin. Leave their encoding intact.

```sh
docker run --rm -i --network=none --read-only --cap-drop=ALL \
  --mount "type=bind,src=$GATEWAY_DATA,dst=/data" \
  "$PAY_IMAGE" import-recovery < "$report"
```

The operator view keeps the 30 latest comparisons by check time. **Details**
shows the original and restored counts. Re-importing an identical report
has no effect. Conflicting timestamps, invalid inputs and damaged history
stop the import. Preserve `recovery-history.json` for investigation if the
history is unreadable. The browser has no write access to backups.
Test the Bitcart database, proxy, external dependencies and sign-in
separately. A successful gateway comparison alone cannot certify recovery.

### Optional digital products

`DigitalFiles` is off by default. Enable it only for trusted merchants.
**Files** accepts PDF, JPEG and PNG files with simple names up to 2 MiB each,
64 files and 32 MiB per store. The proxy must accept 3 MiB JSON requests for
the upload action. Type and size checks are not malware scanning. Review
materials separately. Never upload private keys or other credentials.

Choose an uploaded file when editing a product. The invoice keeps that
version. Only unused files can be removed. File contents are encrypted with
a key derived from the service admin key. Include the entire private data
directory in backups. The offline check verifies decryption and references.

Open a paid invoice and choose **Create download link**. Send the link to the
buyer privately. It is a bearer credential, valid for one download within
24 hours. Replacing it invalidates the previous link. The service checks the
original invoice, store, full amount and Bitcart status before issue and
redemption. Refund requests, exceptions and paused stores block downloads.
The link is consumed before the response is written. If a transfer fails,
the merchant can issue a replacement. There is no automatic delivery or
payment acceptance based on the buyer's browser.

### Connected applications

This feature requires both `Applications` and `MerchantAPI` in the console
configuration. Keep it disabled until the operator has provisioned a trusted
server application and an appropriate API route. The hosted pilot proxy only
exposes the console and health check.

1. In **Applications**, an administrator verifies the publisher and registers
   the HTTPS origin and maximum permission. Verify domain ownership and the
   exact return path manually. Leave **OAuth callback URL (optional)** blank
   for manual codes. For OAuth, register one HTTPS path on the same origin.
   Transfer the client ID and one-time credential securely to the backend.
2. Under **Applications** the store owner reviews the publisher and store,
   checks the permission and approves 1–90 days with the current password
   and any enabled second factor. For manual connections, select a permission
   and enter the code in the application within ten minutes. For OAuth, start
   in the application and check the callback and requested permission. Select
   **Review access** then **Approve and return**, or **Decline** then
   **Decline and return**. Restart at the application after a page reload.
3. The application's backend exchanges the code once. It can read store
   details without wallet keys and retrieve invoices by ID. The invoice
   permission additionally permits new payments. Neither permission covers
   wallet changes, refunds or webhook management. Store API keys belong on
   the backend. Never expose them in browser code, URLs or logs.
4. Revoke a pending or connected grant in **Applications**. Removing an
   application in the operator console disables all its grants. Disabled
   switches, store pauses or owner suspension block access until restored.
   Revoke grants for permanent removal. Manual keys and connections share
   20 slots per store. Expired grants are pruned on the next issue.

For OAuth, the backend must exchange the authorization code within two
minutes using PKCE S256. See the [application API](../docs/iptvos-pay-api.md#oauth-authorization-code)
for callback validation, revocation and retry behavior. Keep request queries
and credentials out of proxy, application and analytics logs.

### Changing a receiving account

Wallet rotation is opt-in. Keep `WalletRotation` off unless this instance
uses a private Bitcart backend with 11Pay as its only invoice and wallet
writer. Before enabling it, ensure every affected merchant can access the
console. The wallet API then supports enrollment and identical retries only.
It cannot replace or remove a connected wallet. Adding a second network
uses the same invoice checks and interruption recovery as replacement.

In **Wallets**, an owner with a password can choose **Change wallet** for
BTC or LTC. Use a dedicated watch-only extended public key. Review the store,
network and both public keys. Compare the whole new key with the wallet, then
type its last six characters, the current password and any required second
factor. The key does not prove who owns the wallet.

Owners see their public keys in full, and **Change history** lists every
change with the old and new value. Team members and administrators do not see
them in the console. The history is part of the store record. A version older
than this feature drops it on the next change of that store, so keep a copy of
the journal before going back to one.

11Pay checks the store's local orders and Bitcart's filtered invoice list.
Retry interrupted requests with their original references. An unresolved
request requires a five-minute wait after its latest attempt before a fresh Bitcart check can clear
the rotation hold. Existing invoices must settle or expire first. Keep the
old receiving account. The previous watch wallet stays in Bitcart. Verify
the first new checkout address independently.

If the change is interrupted, new invoices stop. Reload **Wallets** and
use **Finish wallet change**. This rechecks the exact replacement and
finishes the original change, even if the feature flag was switched off.
A mismatched wallet set needs operator investigation. Never edit the journal
to undo a change. Before rollback to an older binary, check a stopped copy
with `verify-backup` and finish all outstanding changes (`moves` must be
zero). Older binaries do not recognize this hold.

### Operator chain reports

The admin **System health** screen distinguishes authenticated API reachability
and service readiness from manually imported chain observations. The normal
gateway credential does not have Bitcart server management permission.

From a trusted operator environment with an existing authorized Bitcart
session, pipe a fresh JSON response from the matching instance's
`GET /manage/syncinfo` to `/iptvos-pay import-syncinfo` on standard input
inside the running gateway container. Keep the upstream credential outside
11Pay. Each import replaces the snapshot. The command keeps only daemon
labels, connectivity, availability, sync flags, local and upstream heights
and the local import time for BTC, LTC, ETH, TRX, BNB and MATIC. Invalid input leaves the last report intact.
The operator must check the instance and network before importing.

**Check now** reads the current snapshot without contacting nodes. The
gateway does not schedule imports. The screen separates configured BTC/LTC
networks from **Monitoring only** observations for ETH, TRX, BNB and MATIC.
An observation never changes allowed payment methods. Token transfers and
sender attribution require separate validation. A disconnected daemon may
omit its height. When the upstream height is available and greater than the
local height, the screen shows the gap even if the daemon reports sync.
An unavailable daemon may be stopped or unreachable. Reports are stale five minutes after import. The
clock records import time, not when the upstream node last saw a new block.

## Personal display preferences

In **Account → Date and time**, choose the date format, device time or UTC,
and a 12- or 24-hour clock. These settings belong to the signed-in person,
including when they switch stores. The dashboard groups invoices by day in
the selected time zone. Exports, UTC report boundaries, store currency and
checkout amounts do not change. A date format does not translate the console.

Dashboard status totals include every invoice visible to the signed-in role.
The seven-day chart counts all dated invoices in that period. Only recent
invoice search is capped at 500 records. Use Reports for older orders.

## Connect a store from the IPTV OS panel

Use builds of both services from the same integration branch. In **Developers**,
issue a named key with **Panel** access for each seller's own store. Keep
the store key active while its invoices are open. In panel payment settings,
enter the public HTTPS API origin and the payment key under **11Pay**. Select
**Verify and connect**, check the store identity, then explicitly opt in with
**Enable 11Pay**. A connected store starts disabled. Choose a three-letter
currency supported by your store and check any storefront method restrictions.
An HTTPS panel URL enables signed callbacks. The panel rechecks the invoice
with the original provider before delivery and continues polling without a
public callback. Turning off new orders does not cancel open invoices.

## Optional hosted store subscriptions

Self-hosted installations are free. Leave `PAY_HOSTED_STORE` unset. The
installer and the 11SYS self-hosted image do not enroll anyone in a plan.

For a dedicated hosted installation, first configure the console, HTTPS
checkout and one root store in EUR with a receiving wallet. Verify that
Bitcart can quote EUR. Set `PAY_HOSTED_STORE` to that store's 11Pay ID
in the gateway service environment using a private Compose override and
recreate the service. Verify the collection store before adding merchants.
This setting binds the journal to that store. Keep the override with the
deployment configuration and restore it with the same ID. Startup rejects
switching collectors, dropping the setting or enabling billing for an
existing installation with several stores. Keep at least one wallet on
the collection store. Reserve this store for operator billing.

Each other store, including a reseller's store, has its own subscription.
In **Subscription**, the owner can open an invoice for EUR 9.00 and pay
through checkout. Renewal is manual. A month runs from verified activation
or the previous paid-through date if still active. The billing day stays
anchored in UTC across short months. An expired term starts again on
verification. No background task opens invoices or debits wallets.

An inactive plan blocks new customer invoices. Existing orders and
idempotent retries of created payments remain available. A separate
operator pause survives renewal. After an interrupted request, retry
the original invoice from Subscription. Do not pay twice. The gateway
checks terminal payments in the background and supports manual refresh.
Only an exact, complete, exception-free payment grants time.

For a disputed payment, verify the original invoice and resolve the
difference with the merchant. The owner can recheck a corrected payment.
In **Stores**, the administrator can close a resolved exception with
password and any configured second factor. Closing grants no time, returns
no funds and permits a fresh invoice. Handle refunds after activation
manually and pause the store separately if needed.

### Development-only receiver tests

Run `go test -race -tags paylab -run '^TestReceiver' .` from `pay/`.
The lab assigns a separate, previously unused public receiving address to
each synthetic order and asks Bitcart for a single wallet. Tests cover
concurrency, retries, held reservations, restart and mismatched responses.
The experiment has no checkout endpoint, production switch or settlement
authority. Standard builds exclude it. Never use a live wallet or a copy
of a deployment journal for these tests.

The lab reconciles a complete list of public wallets per store and coin
against synthetic Bitcart store and wallet responses. It checks membership,
asset and destination before allocation. A failed refresh, restart or
five-minute timeout freezes new allocations for the affected pool. A
removed wallet stays retired. Use a fresh **synthetic** version 2 journal
for this test suite. Version 1 lab files are rejected. This check cannot
prove ownership or detect a stale backup. It does not authorize real funds.
