<a href="https://iptv-os.com/"><img src=".github/assets/iptv-os.svg" width="100%" alt="IPTV OS 2.0 — Your panel, on your own server. Free to install on Ubuntu."></a>

<p align="center">
  <strong><a href="https://iptv-os.com/">Website</a> &nbsp; · &nbsp;
  <a href="https://iptv-os.com/install">Install guide</a> &nbsp; · &nbsp;
  <a href="https://docs.iptv-os.com/">Manual</a> &nbsp; · &nbsp;
  <a href="https://iptv-os.com/marketplace">Marketplace</a> &nbsp; · &nbsp;
  <a href="https://iptv-os.com/changelog">Changelog</a> &nbsp; · &nbsp;
  <a href="https://iptv-os.com/discord">Discord</a> &nbsp; · &nbsp;
  <a href="https://t.me/iptv_os">Telegram</a></strong>
</p>

# IPTV OS

Run live TV and video on demand on your own Ubuntu server. Manage channel lineups, subscriber access and resellers from one web panel. Start with one server and add load balancers as your audience grows.

The **self-hosted core is free to install**. You choose the infrastructure and supply the media. Optional paid modules and services are available through the [IPTV OS Marketplace](https://iptv-os.com/marketplace).

[**IPTV OS 2.0.0 Stable**](https://github.com/IPTVOS/iptvos/releases/tag/v2.0.0) · [Release notes](https://iptv-os.com/changelog) · [Report a bug](https://github.com/IPTVOS/iptvos/issues/new/choose)

> [!IMPORTANT]
> IPTV OS does not include channels, playlists or subscriptions. Only distribute media you have permission to use.

## Start with one server

Use a fresh Ubuntu installation on **amd64** or **arm64**. Reserve extra disk space for your library and backups.

| Server | Minimum | Recommended |
| --- | --- | --- |
| Ubuntu | 24.04 LTS | 26.04 LTS |
| Memory | 2 GB | 4 GB or more |
| Disk | 20 GB | 40 GB or more |

```bash
curl -fsSL https://iptv-os.com/install.sh | sudo bash
```

1. **Check network access.** You need root or sudo access and ports 80, 443, 8444 and 8445 available.
2. **[Follow the installation guide →](https://iptv-os.com/install)** Review the [installer](panel/deploy/install-panel.sh). Streaming starts automatically. After DNS is ready, run `sudo iptvos domain <your-domain>` to enable HTTPS. Use the one-time setup token to [create the owner account](panel/docs/manual/en/getting-started.md).
3. **Test a stream.** Add an authorized [live source](panel/docs/manual/en/live-streams.md), group it into a bouquet and test playback. Enable two-factor authentication and [make a backup](panel/docs/manual/en/backups-and-updates.md) before inviting your team.

Moving from an existing panel? Read the [XUI.one migration guide](https://iptv-os.com/features/migrate) before importing data.

## Inside the panel

The screens below use sample data. Select a screenshot to see it at full size.

<table>
<tr>
<td width="50%">
<a href="panel/docs/manual/public/tour/bouquets-en-dark-1280.webp">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="panel/docs/manual/public/tour/bouquets-en-dark-1280.webp">
  <img src="panel/docs/manual/public/tour/bouquets-en-light-1280.webp" alt="Bouquets in the admin panel, with channel and library counts for each lineup">
</picture>
</a>
<br><strong>Build a lineup</strong><br>Group channels and libraries into bouquets, then assign them to packages.
</td>
<td width="50%">
<a href="panel/docs/manual/public/tour/packages-en-dark-1280.webp">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="panel/docs/manual/public/tour/packages-en-dark-1280.webp">
  <img src="panel/docs/manual/public/tour/packages-en-light-1280.webp" alt="Packages in the admin panel, with duration and connection limits">
</picture>
</a>
<br><strong>Define access</strong><br>Choose a duration, set connection limits and decide which bouquets each package includes.
</td>
</tr>
</table>

| What you want to do | Where to start |
| --- | --- |
| Configure live inputs and fallback sources | [Live streams](panel/docs/manual/en/live-streams.md) · [EPG and logos](panel/docs/manual/en/epg-and-logos.md) |
| Organize movies and series for playback | [Library](panel/docs/manual/en/library.md) · [VOD and custom channels](panel/docs/manual/en/vod-and-custom-channels.md) |
| Give resellers their own workspace | [Resellers and credits](panel/docs/manual/en/resellers-and-credits.md) · [Reseller panel](panel/docs/manual/en/reseller-panel.md) |
| Connect another server or track playback | [Servers](panel/docs/manual/en/servers.md) · [Dashboard and statistics](panel/docs/manual/en/dashboard-and-statistics.md) |
| Connect a billing system | [API and WHMCS](panel/docs/manual/en/api-and-whmcs.md) |

<details>
<summary><strong>Explore the source and run the checks</strong></summary>

The [stream engine](docs/stream-engine.md) runs on each server. The [panel](panel/README.md) contains the Go backend, React UI and installation tools. The [test source](cmd/iptv-testsrc) generates synthetic channels for local development.

With Docker running, follow the [CI guide](docs/ci.md) and run the checks from the repository root.

```sh
scripts/ci-local.sh --quick
```

Omit `--quick` to check both Linux packages as well. Read the [release guide](docs/release.md) for package verification and update channels.

</details>

## Help and feedback

- **Getting started** · [English manual](panel/docs/manual/en/installation.md) · [Deutsches Handbuch](panel/docs/manual/de/installation.md) · [Discord](https://iptv-os.com/discord)
- **Bugs and ideas** · [Search issues](https://github.com/IPTVOS/iptvos/issues) or [choose a report form](https://github.com/IPTVOS/iptvos/issues/new/choose). Use synthetic examples and remove credentials and personal data.
- **Security** · [Report a vulnerability privately](https://github.com/IPTVOS/.github/security/advisories/new). Keep security details out of public issues and chat.

## License

The core is source available under the [IPTV OS Community License 1.0](LICENSE).
You can run your own commercial IPTV service and charge for setup and support.
Selling the panel, offering it as a hosted product or bundling it with a paid
server requires separate permission. Keep the [attribution notice](NOTICE)
with your copy. Third-party software and optional paid modules have their own terms.
