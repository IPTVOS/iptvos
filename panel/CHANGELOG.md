# Changelog

## [Unreleased]

## [2.0.4] - 2026-12-31

A large round of repairs across lines, streams, movies and series, the TV guide, custom channels, settings and servers.

### Check after the update
- **Time offset of guide sources.** The panel now reads time zones written as "CET", "+02:00" or "Europe/Berlin"; before, it took them for UTC. If you corrected that with **Time offset**, on the source or on single channels, set it back to **None**; otherwise the hours count twice. Affected sources show a notice after their next import.
- **Protection of playlist links** (Settings › Origin protection, Playlist & API) had no effect before. It works now, so the update switches it off once: switch it on again if you want it. Behind Cloudflare it needs Cloudflare mode. What a viewer opened can be opened again for twelve hours after the lifetime, also when the address changes between IPv4 and IPv6.
- **Custom channels with titles on several servers** may restart once when the panel is updated.
- **Update your stream servers.** Channels keep running until then, with the source rules of 2.0.3. Movies from a playlist play from a stream server, and provider proxies are used there, only with the new version. A provider locked to one address must allow the address of the server.
- **Unpaid manual orders close after 7 days** and free their coupon and reward balance. A late payment can still be confirmed.
- **API:** renewing a line without an expiry answers 409 `line_never_expires`. A renewal with a bigger package can cost more than the package price; the new field `charged` names the credits taken. Importing playlists over the API changes the servers, catch-up days and EPG ids of existing channels only with `update_servers`, `update_archive` and `update_epg`.

### Added
- **Movies and series play from their stream servers.** Choose the servers in the import, on a title's page or for many titles at once; none chosen means Main. HLS movies (.m3u8) play too.
- **One page per title** with its links, files, servers, category and bouquets, also for titles TMDB does not know. Edit or remove links, move or delete titles, and use bulk actions for many. A link you edited stays; **Use the playlist's link** brings the old one back. Roles that may not see sources do not get the links.
- **Movies follow their provider.** When a provider changes its host or login, movies and episodes get the new address and keep their metadata, category and servers. Titles the provider removed are marked **No longer listed** and can be filtered and deleted; nothing is deleted by itself. When a provider gives an address to another movie, the old title no longer plays the wrong film: its link is marked **Link belongs to another title**, viewers do not see it, and the next import adds the new one. If the provider only renamed the film, **It is the same title** brings it back. If a list comes with less than half of its entries, only what is missing twice in a row is marked.
- **Change package.** Move a line to another package without extending it; the price is shown first.
- **A bigger package on renewal pays the difference for the time left**, in the panel, for resellers, in the API and in the shop, always shown before confirming. A smaller package gives nothing back.
- **Deliver now** delivers a paid order that failed, exactly once.
- **Import as backup.** Matching playlist entries can be added as backup sources of your existing channels, those of one country only; the bar shows how many were left out.
- **More in Mass edit:** catch-up days, user agent and referer.
- **New problem filters** for channels with a frozen picture, no audio, looping or a low bitrate.
- **Custom channels have their guide**, with the exact length of each file, and say why a title does not play. When a server is away for 30 seconds, another of the channel's servers plays the titles it has.
- **IPTV OS EPG on the EPG page.** Start the free trial there when it is open for your panel, and see the days left. It comes after your own sources unless you give it a lower number.
- **Catch-up in the web player** and in the box portal opened in a browser. The box portal also speaks French and Spanish.
- **Four more setup steps:** domain, e-mail, two-factor sign-in and backups.
- **Integrations say what is wrong.** E-mail, TMDB, proxycheck and Cloudflare show their last use and last error, and Settings › E-mail lists the e-mails that were not sent.
- **Newsletter report** of who did not get a newsletter and why.

### Changed
- **Editing saves only what you changed**, on lines and in the settings. A renewal or another admin's change that arrives meanwhile stays, and leaving with unsaved changes asks first.
- **Importing again keeps your settings.** Servers, catch-up days, EPG ids and links you edited stay unless you choose to replace them. A source from another host does not keep the old one's cookies and headers.
- **Changing sources rarely interrupts a channel.** New backups, a changed user agent, referer, header or proxy leave viewers connected; the new value is used from the next connection to the source. If the source being played is removed or its provider disabled, the channel goes on with the next one left after a short stall. This also holds on servers that relay the channel.
- **Provider settings apply to playback:** its user agent and its proxy are used for its sources, and a disabled provider's sources are not played.
- **Movies count in the connection limit of their provider**, with its extra accounts, and together with the stream servers in the limit of a line.
- **One clear channel status** in the list, the filters, the counters and the editor, with the reason when a channel is down. The dashboard, Servers and Incidents use the same list of problems, and an outage is reported once, with one all-clear. Incidents of deleted channels and disabled providers close.
- **Cloudflare keeps your proxy setting**, and the panel deletes only DNS records it created. Records managed before this version stay at Cloudflare. If Cloudflare refuses to delete a record, the page tells you. A token for some of your zones works too.
- **Failed and missed backups** are reported and made up for. Backups and the copy before an update leave as much free as the database holds (256 MB to 1 GB). Without that room the oldest automatic backups go first, never the newest and never one you made yourself. Also, a backup dated in the future no longer stops the next ones.
- **Address history and provider lock.** Playlist and guide downloads no longer decide a line's internet provider. Guide links follow the allowed addresses and countries of a line only.
- **Lines that never expire stay that way.** Extending one is refused; in bulk they are skipped and counted.
- **Staff rights:** team members reach every list their pages need. Public updates of an incident belong to the support right.
- **Movie and series statistics** are kept for 400 days, like the others.
- **Pages that show no lines and large libraries load faster**, and very large channel lists stay responsive.

### Fixed
- **The import works when more than one stream server exists**; its button was disabled.
- **Movies:** a pause of more than a minute, a source that breaks off, and a provider's own headers no longer end playback. The next movie or episode starts at once on a line with one connection. Posters stored in the panel appear in the apps, series with a new episode move up, and titles in two languages stay two titles. Merged titles keep category and watch positions, and "1917" is no longer read as a movie from 1917.
- **Live:** the web player and the box portal come back after an interruption, and an outage no longer signs viewers out. All ten backup sources are used; before, the tenth was ignored. Returning to the main source waits for a free connection.
- **"Disconnect all devices"** ends running streams on the stream servers too.
- **The PIN lock** covers movies, series and "Continue watching".
- **Viewers who reach the panel over IPv6 and a stream server over IPv4** can play.
- **Catch-up matches the guide**, also at the edge of the archive and in the hour that occurs twice in autumn. Players get up to 7 days of past programmes.
- **TV guide:** an empty, run-out or half file no longer replaces a guide that still has programmes, older encodings are read, more channels find their guide by name and never get the one of another country, a country of an IPTV OS EPG pack that cannot be read keeps its guide, and the guide for players is prepared once and shared.
- **Options without effect are gone** from custom channels: encoding, output resolution and audio language. The servers play the files as they are.
- **Bulk actions** keep only the unfinished lines selected, and say so when the result is not clear.
- **Orders and ledger:** older orders can be loaded, money is added up per currency, and a renewal keeps the prices it was ordered with.
- **Texts in every language** may be as long as in English; the limits count letters. The same holds for the names of providers, categories and bouquets.
- **Tickets:** due times are right on days the clock changes, and the overdue filter works. Short words such as "TV" and translated articles are found in the help search. The history says why an e-mail failed.
- **Webhooks:** a slow address no longer delays the others, and retries use the current address and secret. The reason of a failed backup arrives as text.
- **Newsletter:** it pauses when the mail server is down, has reached its sending limit or refuses everybody, and goes on where it stopped.
- **Password links:** setting a password ends all links sent before it.
- **An interrupted update is finished or taken back.** If the server goes away in the middle, the Updates page offers **Finish the update**, and `sudo iptvos update` does the same. If the new version does not start, the server returns to the previous one. A long database change is waited for.
- **The installer never sets up a new panel over an existing one.** If the disk of the database is not mounted, it stops and changes nothing. A first install that was cut off goes on with the options you gave it, and it waits for Ubuntu's own updates.
- **A failed restore no longer leaves the panel down.** The current panel is kept until the restored one answers. If a step fails, the server puts it back, starts it and names the step and what to do next.
- **An update goes back to the version that really ran**, also when an earlier update was cut off, and it waits at most two hours for database changes. Your own database queries no longer keep it waiting.
- **Room for the dump before an update:** automatic backups on another disk are left alone. An interrupted update of the stream engine is completed by the next one.
- **The installer recognises an unmounted database disk in more cases** and stops instead of creating an empty database.
- **Restoring a backup empties the cache**, so everybody signs in again. A restore, an update and the installer never run at the same time.
- **`iptvos cert renew`** works again and also renews the stream servers' certificates. The database starts again by itself after a crash.
- **Statistics:** a restart of the panel no longer counts every viewer as a new start.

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
