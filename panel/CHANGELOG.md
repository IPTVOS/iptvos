# Changelog

## [Unreleased]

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
