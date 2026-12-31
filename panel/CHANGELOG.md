# Changelog

## [Unreleased]

## [2.0.3] - 2026-12-31

### Fixed
- **HTTPS for domains added in the panel, also when it was installed without a domain.** Settings › Domains promised a certificate on the first visit, but the web server only asked for one when the panel had a domain of its own (`iptvos domain`). Domains of resellers and storefronts get theirs too.
- **Cloudflare token with an IP filter.** The panel stored a token that Cloudflare refuses from this server and showed "Connected" with 0 zones. It now tries again over IPv4 when IPv6 is refused, stores only a token that can read zones, and names the address to allow.

## [2.0.2] - 2026-12-29

### Removed
- **BTCPay Server is no longer a payment method.** Take crypto with 11Pay, or use manual payments. The update deletes the stored BTCPay connections and their keys, for the operator and for resellers. A storefront that took BTCPay takes 11Pay instead: **connect 11Pay after the update**, or allow manual payment, or nobody can pay there.
- Paid BTCPay orders stay in the list. The panel no longer checks open ones: look in BTCPay whether the money arrived, then choose **Payment received** or **Cancel order** under Orders. You can delete the panel's webhook and API key in BTCPay afterwards.
- The server command `iptvos btcpay`, and the setup fields and endpoints for BTCPay in the admin API.

### Added
- **Main currency** (Shop › Payments › Currencies): choose the currency your prices are in, EUR by default. Amounts are not converted when you change it, and your own storefronts that sell in the old main currency move along.
- **Exchange rates update by themselves** every 12 or 24 hours, your choice, from [Frankfurter](https://frankfurter.dev). Each currency is Automatic, Manual or Not offered. If you never set up further currencies, they are Automatic after the update and the panel contacts `api.frankfurter.dev`; set them to Manual or Not offered to stop that. Rates you typed stay as they are.
- **Settings › Shop & Payment** leads to the shop, payment and currency settings, which are under Shop.

### Changed
- Exchange rates come from Frankfurter only. The second source is gone; when a fetch fails, the last rates stay in use.

## [2.0.1] - 2026-12-29

### Added
- **Optional 11Pay checkout (Beta)**. Operators and resellers can connect their own 11Pay store and enable it next to BTCPay Server or manual payment. Open orders keep the provider they were started with. Money that arrives late, short or unmatched closes the order with a notice to the seller and never delivers it.
- The integrations overview and the status page include 11Pay. A paused BTCPay Server no longer marks the shop as partly unavailable.
- `iptvos btcpay status|pause|resume` on the panel server reports the open BTCPay orders and stops new ones, for a change to another provider.

## [2.0.0] - 2026-12-23

IPTV OS 2.0.0 is the first public Stable release of the self-hosted panel and streaming engine. Install the core for free on your Ubuntu server and bring your own licensed media.

### Added

- **Install on Ubuntu 24.04 or 26.04 LTS** on amd64 or arm64. The installer detects the server address and starts streaming automatically. Add your domain and HTTPS when ready.
- **Manage live TV and video on demand** with channel groups, a media library and programme guides.
- **Protect provider addresses** with a server relay for remote video files.
- **Organize subscriber access** with bouquets, packages, connection limits and reseller workspaces.
- **Add load balancers** to distribute streams across your servers.
- **Back up the panel and verify signed updates** before rolling out new versions.

Read the [installation guide](https://iptv-os.com/install) and [operator manual](https://docs.iptv-os.com/). Report bugs through [GitHub Issues](https://github.com/IPTVOS/iptvos/issues/new/choose). Use the [private security reporting form](https://github.com/IPTVOS/.github/security/advisories/new) for security concerns.
