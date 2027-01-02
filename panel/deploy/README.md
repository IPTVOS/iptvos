# IPTV OS – Operator guide

How a self-hosted IPTV OS panel is installed on your own server, how it is
updated and backed up, and how the features that need an operator decision
work. For development (local Docker setup, architecture, API details) see the
README of the source repository.

- [1. How it runs](#1-how-it-runs)
- [2. Installation](#2-installation)
- [3. First start](#3-first-start)
- [4. The `iptvos` command](#4-the-iptvos-command)
- [5. Updates](#5-updates)
- [6. Backups](#6-backups)
- [7. Load balancers](#7-load-balancers)
- [8. Day-to-day features](#8-day-to-day-features)
- [9. Security notes](#9-security-notes)
- [10. Troubleshooting](#10-troubleshooting)
- [11. The release layout the installer expects](#11-the-release-layout-the-installer-expects)

---

## 1. How it runs

Everything runs on **one server of yours** (the Main server), natively as
systemd services – no Docker:

| Part | Unit | Runs as | What it is |
|---|---|---|---|
| the panel | `iptvos-core` (`iptv-core`) | `iptvos` | admin and reseller panels, customer area, shop, Xtream API, its own backups |
| database | `iptvos-db` (PostgreSQL from Ubuntu) | `postgres` | the panel's data, on `127.0.0.1` only |
| cache and sessions | `iptvos-cache` (Redis from Ubuntu) | `redis` | on `127.0.0.1` only |
| stream agent | `iptvos-agent` (`iptv-agent`, `iptv-worker`) | `iptvos` | reads the channels' sources and serves viewers (see `docs/stream-engine.md` of the repository) |
| HTTPS | `iptvos-web` (Caddy) | `iptvos` | ports 80 and 443; certificates from Let's Encrypt with a domain; forwards the stream agent's viewers (below) |

**The panel's server serves viewers too** ("Main" on the Servers page): a
one-server install needs no load balancer. The agent enrolls with the panel by
itself and listens next to Caddy: viewers on
`127.0.0.1:8447` (Caddy forwards the agent's paths that carry the panel's token
or the agent's session, on the panel's address and on the play domain's names),
the play domain's ACME answers on `127.0.0.1:8446`, and the relays to the load
balancers on port 8445 (mutual TLS, not through Caddy). Caddy serves the play
domain with the certificate the panel sent the agent (a copy in
`/var/lib/iptvos/caddy/play.pem`); `iptvos-playcert.path` reloads Caddy when it
is renewed.

The panel needs no account and sends nothing anywhere by itself. The only
outside addresses it reads are the public release channel file and, when you
update, the release files (section 5). While the release repository is private,
the server reads both through GitHub's API with a release token (section 11).

**What the server needs**

| | Minimum | Recommended |
|---|---|---|
| OS | Ubuntu 24.04 LTS (supported) | Ubuntu 26.04 LTS, fresh install |
| Architecture | amd64 or arm64 | |
| RAM | 2 GB (the installer stops below) | 4 GB or more |
| Disk | 20 GB free under `/var/lib` (the installer stops below) | 40 GB or more, SSD/NVMe |
| Network | public IPv4 | 1 Gbit/s or more – every viewer pulls the full stream bitrate |
| Ports | 80 and 443 free; 5432, 6379, 8080 and 8090 free on `127.0.0.1` | |
| Domain | optional | an A record pointing to the server, for HTTPS |

## 2. Installation

As root on the server:

```bash
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash
```

With a domain (the DNS record must already point to the server):

```bash
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --domain panel.example.com --email you@example.com
```

The installer asks for nothing it can choose itself, and never for a password
of the server. At the end it prints the panel's address
(`http(s)://<domain or IP>/<access code>`) and the **setup token** – once,
on the run that created it.

| Option | Meaning |
|---|---|
| `--channel stable\|beta` | release channel (default `stable`; `beta` while no stable release is published) |
| `--version <x.y.z>` | install this version instead of the channel's newest |
| `--package <file>` | install a downloaded package; `SHA256SUMS` and `SHA256SUMS.sig` must lie next to it |
| `--base-url <url>` | a mirror of the releases with the same layout (section 11) |
| `--release-token-file <file>` | while the repository is private: a file with a GitHub token that can read its releases (section 11); kept in `/etc/iptvos/release-token`, root only |
| `--domain <name>`, `--email <address>` | the panel's domain with HTTPS, and the e-mail for certificate notices |
| `--ip <address>` | override the automatically detected streaming address, for example behind NAT. Add HTTPS later with `sudo iptvos domain <name>`. |
| `--restore <file>` | restore a backup made in the panel (section 6); asks for its passphrase |
| `--no-firewall` | leave `ufw` alone |
| `--dry-run` | check the server and show what would be done; changes nothing |

What it does:

1. **Checks the server** (read only): root, systemd, Ubuntu 26.04 or 24.04,
   amd64/arm64, memory, free disk, the ports above. Anything missing stops it
   before a change is made.
2. Installs from **Ubuntu's own packages**: PostgreSQL (16 on 24.04, 18 on
   26.04), Redis, FFmpeg, curl, jq, OpenSSL, `ufw`. Their own services stay off;
   IPTV OS runs its own database service on `/var/lib/iptvos/db`.
3. Reads the release channel, downloads the package of this server's
   architecture and **verifies the signature** (Ed25519, the key is part of the
   installer and equals `deploy/release-signing.pub`). A changed or unsigned
   file is refused.
4. Unpacks it to `/opt/iptvos/releases/<version>`, points `/opt/iptvos/current`
   to it, copies the agent and its workers to `/opt/iptvos/bin` and writes
   random secrets to `/opt/iptvos/.env` (mode 600). The release files (both
   architectures) stay in `/opt/iptvos/dist/<version>`: the load balancers get
   the release from this server only (section 5).
5. Creates the database (superuser `iptv` for maintenance, the panel's own role
   `iptvos_app` without superuser rights), restores a backup with
   `--restore`, starts the services and waits until the panel answers.
6. Adds firewall rules (never resets yours): SSH (rate limited), 80, 443, 8444 (the
   load balancers' link to the panel) and 8445 (their relays from the panel's own
   stream agent).

**Running it again is safe:** secrets, data and the database are kept, the
services are written again. When a newer release is out it is installed as an
update (section 5); an older one is refused. The setup token is not printed
again.

**Files on the server**

| Path | Content |
|---|---|
| `/opt/iptvos/.env` | secrets and server-level settings (mode 600) |
| `/opt/iptvos/core.env`, `redis.conf`, `Caddyfile` | generated by `iptvos render` |
| `/opt/iptvos/releases/`, `current` | installed releases (the last three are kept) |
| `/opt/iptvos/bin/` | `iptv-agent`, `iptv-worker` (copies, not links: an agent upgrade starts the program at this path) |
| `/opt/iptvos/release-signing.pub` | the key releases are checked with |
| `/opt/iptvos/dist/<version>/` | the release files the load balancers get from this server (`SHA256SUMS`, its signature, the amd64 and arm64 packages; kept with the releases) |
| `/etc/iptvos/release-token` | only while the repository is private: the release token (root only, 0600; section 11) |
| `/opt/iptvos/channels/` | only with the release token: the channel files the server read for the panel |
| `/etc/iptvos/agent.json` | the stream agent's configuration (written once; only a missing VOD library is added to it, see below) |
| `/var/lib/iptvos/agent/vod/` | the stream agent's VOD library, its import state and cache (`library/`, `state/`, `cache/`); on a larger data disk `<mount point>/iptvos-vod/` instead |
| `/var/lib/iptvos/db` | the database |
| `/var/lib/iptvos/core` | the panel's data folder; its backups in `core/backups` |
| `/var/lib/iptvos/backups` | database dumps taken before each update (root only, the last two) |
| `/usr/local/bin/iptvos` | the management command |

## 3. First start

1. Open the address the installer printed. The page **Set up your panel** asks
   for the setup token and creates the **owner** account. Lost the token before
   that? `sudo iptvos setup-token` shows it again while the panel has no team
   account.
2. Turn on two-factor authentication under *My account* (sidebar) right away.
3. *Settings › General*: server name, language, time zone. *Settings › E-mail*:
   set up sending (needed for password resets and invitations).
4. *Maintenance › Backups*: set a passphrase and a schedule (section 6).
5. *Providers*, *Channels*, *Bouquets*, *Packages*, *Lines*: as in the manual.

A domain can be added later with `sudo iptvos domain panel.example.com you@example.com`.

## 4. The `iptvos` command

| Command | What it does |
|---|---|
| `iptvos status` | health of every service, version, free disk |
| `iptvos logs [service] [-f]` | last 200 log lines; services: `core`, `agent`, `caddy`, `db`, `cache` |
| `sudo iptvos restart [service…]` | restart everything or some services |
| `sudo iptvos stop\|start <service…>` | stop / start services |
| `sudo iptvos update` | install the newest release of the channel (signed) |
| `sudo iptvos update --check` | is a newer release available? |
| `sudo iptvos update --channel beta` | follow another channel (`stable` once a stable release is published, or `beta`) and update; the panel's setting follows |
| `sudo iptvos update <file.tar.gz>` | install a package (`SHA256SUMS` and `SHA256SUMS.sig` next to it) |
| `sudo iptvos restore <backup> [--force]` | restore a backup of the panel (section 6) |
| `sudo iptvos setup-token` | the setup token, while the panel has no team account |
| `sudo iptvos domain <name> [email]` | set the domain (HTTPS); `--none` removes it |
| `iptvos version` | installed version |

`sudo iptvos help [group]` lists the commands by group (panel, access, servers, streams, maintenance, diagnostics); colours
only on a terminal (`NO_COLOR=1`: none). The operator commands of #186 – the full list with every option is the
manual's chapter *The iptvos command* (`docs/manual/en/server-commands.md`):

| Command | What it does |
|---|---|
| `sudo iptvos url` | the panel's addresses with the admin access path |
| `sudo iptvos admin list\|password <user>\|2fa-off <user>\|unlock <user\|ip>` | team accounts: list, a new random password (shown once; sessions and API keys end), 2FA off, failed sign-ins forgotten |
| `sudo iptvos servers`, `versions` | Main and the load balancers; every agent's version against the panel's |
| `sudo iptvos lb update <name>\|--all` | a load balancer updates itself to the panel's version through its updater (#181), asked through the panel – never SSH from here |
| `sudo iptvos cert status\|renew` | Caddy's certificate for the panel's domain and the stream servers' certificates; renew: check now |
| `sudo iptvos maintenance list\|announce\|start\|end\|extend\|cancel` | maintenance windows (the status page, #187) |
| `sudo iptvos status-page on\|off\|status`, `backup now\|list` | the public status page; backups |
| `sudo iptvos move start <address>\|status\|cancel\|mark-moved <url>`, `move finish` | move this panel (Main) to another server (section 6): the old Main prepares the move and its backup and prints a one-time code; `move finish` on the new server takes over. The passphrase and the code are asked for on the terminal (or read from standard input), never taken as arguments |
| `sudo iptvos doctor` | every check of this server and the panel, each with the next step |
| `sudo iptvos firewall status`, `ports` | ufw and the panel's ports; what listens and whether it is reachable |
| `sudo iptvos support-bundle` | `/root/iptvos-support-<time>.tar.gz` (0600): status, doctor, logs, the names of the `.env` settings; no passwords, keys, tokens or line logins |
| `sudo iptvos access-path rotate` | a new random access path for the admin panel; the new address is shown once, the old path stops at once (`.env`'s `ADMIN_PATH` follows) |
| `sudo iptvos channels [--down\|--no-server]` | the live channels: state, viewers, why one is down; `--no-server`: those without a stream server |
| `sudo iptvos channel restart\|stop\|start <id\|slug>` | restart (its sources read again, viewers stay), stop (off its servers until started) or start a channel; start and restart wait for it to answer |
| `sudo iptvos connections [--line <name>] [--server <name>]`, `kick <line\|ip>` | who watches what, on which server, from which address; end the connections of a line or an address now |
| `sudo iptvos line show\|enable\|disable <name>`, `line extend <name> [days]` | a line's state, expiry and connections; let it play / stop it; extend it by days or, without, by its package |
| `sudo iptvos db size\|vacuum\|shell` | the database's size and largest tables; `VACUUM (ANALYZE)` (nothing locked); `psql` through PostgreSQL's local socket (no password): it starts as the panel's role, but the socket trusts every login, so it is a superuser-capable shell for root (`\c - iptv`), not a limited one |
| `sudo iptvos uninstall [--keep-data] [--no-dump] [--yes]` | remove IPTV OS: asks for the server's name to be typed (`--yes` for scripts); a final database dump and the `.env` its data needs stay in `/root/iptvos-final-<time>/` (root only) unless `--no-dump`; `--keep-data` keeps `/var/lib/iptvos` and always (even with `--no-dump`) copies `.env` and `/etc/iptvos/agent.json` there, never the release token. The Ubuntu packages and the firewall rules stay |

The panel commands run `iptv-core ctl` with the panel's `ADMIN_TOKEN` from `.env` in that process's environment only
(never on a command line, never printed) against the panel on 127.0.0.1:8080. The token is an owner-level key that the
panel accepts only from the server itself (`ADMIN_TOKEN_FROM` in `.env`, default `127.0.0.1,::1`; IPs or CIDR ranges,
or `any`) and on the first-run page "Set up your panel"; through Caddy it is refused, so scripts and shops use personal
API keys. `POST /api/admin/accounts/{id}/password` and the sign-in unlocks take only it or the owner.

A load balancer has the same command name (`/usr/local/bin/iptvos`, written by the installer's updater set-up; it
runs `/opt/iptvos/lib/lbinstall.sh cli`): `status`, `check`, `logs`, `restart` (by handover), `update` (to the
panel's version, which the panel sends with its policy), `drain on|off`, `cert status|renew`, `enroll <code>`,
`main-address <address>` (Main moved to another server: the agent checks that the new address answers with
the link CA it already trusts, then reconnects there; `--show` prints the address in use),
`firewall status`, `ports`, `test <channel>`, `support-bundle`, `uninstall`. Existing load balancers get it with
their next *Update agent* over SSH.

## 5. Updates

The panel reads the **public release channel file** of its channel
(*Maintenance › Updates*, `stable` or `beta`) and shows when a newer version is
out. *Stable* can be chosen once a stable release is published (until then it is
shown greyed out, "No stable release yet", and the panel stays on beta; a panel
on beta is never moved by itself). The file and its signature are all it fetches; nothing about the panel is
sent. The owner starts the update with **Update now**: the panel queues a job,
the host runs `iptvos update` as root (`iptvos-jobs.path`) and the page shows
its log. By hand on the server:

```bash
sudo iptvos update --check   # update available: 2.0.0-beta.1 -> 2.0.0-beta.2
sudo iptvos update
```

What an update does:

1. downloads `SHA256SUMS`, `SHA256SUMS.sig` and the package and checks the
   signature and the checksum – nothing unsigned is installed; the files stay
   in `/opt/iptvos/dist/<version>` for the load balancers, with the package of
   the other architecture (`sudo iptvos release-keep` does it again by hand);
2. dumps the database to `/var/lib/iptvos/backups/pre-update-<old version>-<time>.dump`;
3. unpacks the new release next to the running one, switches
   `/opt/iptvos/current`, restarts the panel and Caddy (database, cache and the
   agent keep running) and waits for the panel. If it does not come up, the
   previous release is switched back; if the new panel had already changed the
   database, the dump of step 2 brings it back (`pg_restore`);
4. hands the **stream agent** over to its new program
   (`iptv-agent upgrade`), once, also when the release has new source workers:
   viewers stay connected, the sources keep their connections. The old process stays beside the new one while it still serves
   viewers over HTTPS, movies or catch-up, for an hour at most
   (`upgrade_keep_seconds` in the agent's config; `-1`: they reconnect);
   `iptv-agent status` names it, and stopping the service ends both. If the
   handover fails, the old agent goes on and both programs are put back. An old
   source worker ends when its last source is opened again, or after a day. Only
   an agent from before 2.1 takes new workers in by a drain
   (`iptv-agent drain -then restart`: no new viewers for at most about two
   minutes, the sources reconnect once).

**Storage of the stream agent.** Installing and updating give the stream
agent what its configuration lacks of the default storage
(`iptv-agent storage-setup`): a VOD library, a cache, two Watch Folders
(`watch/movies`, `watch/series`; more are added in the panel, inside the
directories `vod.watch_roots` of `agent.json` allows, by default only this
`watch` directory), the derivatives HLS, subtitles and poster,
and a recording directory for catch-up and Minute Delay. They go on the disk
with the most free space among the server's writable data disks (`/boot`,
`/home`, Docker's folders and removable media are never used). That is
`/var/lib/iptvos/agent/vod/` (recordings in `/var/lib/iptvos/agent/record/`)
when the disk of `/var/lib/iptvos` has the most room, else
`<mount point>/iptvos-vod/` and `<mount point>/iptvos-record/` on the larger
disk. A cache of 10 % of that disk (at most 500 GB) comes with it. What is set
already stays where it is; nothing is moved. A running agent takes the new
settings by handover; when it may write to a new directory only after a
restart, it restarts once.

Only newer versions come from the channel; a version older than the installed
one is refused.

## 6. Backups

*Maintenance › Backups* (owner only) makes the panel's own backups: the
database, the settings and keys the panel needs to run again (its secret key,
access code, domain …) and its data folder, **encrypted with a passphrase you
set** there. Without the passphrase a backup cannot be opened – keep it
outside the server. Backups are made on request (**Back up now**) and on a
schedule, kept in `/var/lib/iptvos/core/backups` with the number you choose,
and downloaded from the page. Nothing is sent anywhere: copy the downloads to a
place of yours.

**Restore on a new server:** copy the backup file there and install with it:

```bash
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup.iptvos-backup
```

The installer asks for the passphrase (or reads `IPTVOS_BACKUP_PASSPHRASE`),
restores the database and the data folder, takes over the settings of the
backup and starts the panel; you sign in with the accounts of the restored
panel. On an installed server `sudo iptvos restore <file>` does the same; it
refuses a database that already holds a panel unless you add `--force`.
Point the domain's DNS record to the new server.

**Moving Main to another server** (#147): *Maintenance › Move Main* (owner
only) or `sudo iptvos move start <new server's IP>` on the old Main guides the
whole move. It asks for the backup passphrase (to be sure you have it), makes
the move's backup and shows a one-time move code (24 hours, five wrong tries
void it) and the new server's command:

```bash
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --ip <new IP> --restore /root/<backup file>
```

(with `--release-token-file /root/release-token` while the repository is
private: copy `/etc/iptvos/release-token` yourself, the panel never shows it).
Then `sudo iptvos move finish` on the new server asks for the code and claims
the move over the link port: the old Main checks the code and that the new
server holds its link CA (the backup brought it, with `SECRET_KEY`), tells its
load balancers the new address (signed; each checks the address answers with
its link CA) and stops: read only, no viewers. The load balancers keep their
certificates – nothing enrolls again – and their viewers play on through the
bridge (Settings › Streaming). A load balancer that was away, or runs an agent
before protocol 24, is pointed by hand: `sudo iptvos main-address <new IP>` on
it. Then switch the DNS records of the panel's and the play domains to the new
server; once it runs, `sudo iptvos uninstall` on the old one. The manual's
chapter *Moving Main to another server* has every step.

## 7. Load balancers

Load balancers run the stream agent, like the panel's own server. *Servers ›
Add load balancer* takes the server's IP, SSH port, root password and the
SHA256 fingerprint of its SSH host key, read in the provider's console
(`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`): the panel compares the
server's host key with that fingerprint before it sends the password (used for
that login only, never stored), saves the key, checks the system (Ubuntu 24.04 or 26.04,
amd64 or arm64), installs the agent of its own release with FFmpeg, gives it
its storage (VOD library, cache, Watch Folders, recordings on the disk with
the most free space) and enrolls it. *Update agent* does the same again with
the saved key, which no request replaces. For a server without SSH access,
*Install command* gives one line with a one-time code to run as root on it: it
installs the agent from the panel and enrolls it (valid 24 hours, once).

**A load balancer gets the release from the panel's server only**, never from
the internet: the panel serves the files of `/opt/iptvos/dist/<version>` on its
control port 8444. An install brings the panel's link CA (to check the panel's
certificate) and a download token for that install only (over the SSH login, or
in the install command); an enrolled load balancer downloads with its link
certificate. It checks the release's signature with the release key as before.
If the panel's server keeps no package for the load balancer's architecture,
the install says so (`sudo iptvos release-keep` on the panel's server).

After an update of the panel its load balancers follow by themselves, one
after the other (#181): the install sets up an updater on each one
(`/opt/iptvos/lib/lbinstall.sh`, `iptvos-agent-update.path`,
`/etc/iptvos/lbupdate.conf`), which installs the panel's version from the
panel's server by handover when the agent asks for it, never an older one and
never when the agent would have to restart. A load balancer added before needs
one *Update agent* to get it, also one installed before the release came from
the panel's server (its updater still names the old address). Without a play domain, a load balancer added by a public IP
gets a short-lived Let's Encrypt certificate for that address on port 443
(#182); port 80 must be reachable for the CA's check and stays plain HTTP for
older set-top boxes.

**Requirements:** a fresh Ubuntu 24.04 or 26.04 server, root login with a
password (only needed once), and the server able to reach the panel's
control port (8444) at the panel's domain, or at the address given with
`--ip` or `sudo iptvos engine on <address>` (`ENGINE_LINK_HOST` in `.env`,
written by those; nobody edits the file).

**The stream engine and Main (#172).** The engine is on when the panel has such
an address. The panel then writes a one-time enrollment file for the agent of
its own server (`/var/lib/iptvos/core/engine-main.enroll`, 0600, a URL on
127.0.0.1 and a code); `iptvos-main-enroll.path` runs `iptvos main-enroll` when
that file appears, so Main enrolls by itself on install, on update, after
`iptvos engine on`, `iptvos domain` and after a restart. When the address
changes (another `--ip`, `iptvos engine on <other>`, another domain) the agent's
identity names the old one: the host clears Main's enrollment and the agent
enrolls anew for the new address (viewers on this server reconnect once); load
balancers keep the address they were added with until *Update agent*. The same
happens when the database knows an agent this server has no identity of (a
backup restored on a new server): the installer's `--restore` does it, after
a hand-run `iptvos restore` it is `sudo iptvos check --wait`. With the engine
off nothing is cleared. `sudo iptvos check`
answers apart whether the panel is ready (its health check) and whether the
stream engine is ready (the control port is open, Main's agent is enrolled,
runs and reported to the panel in the last 30 seconds), and prints the one next
step when one is not; exit 0 both (or the engine is off on purpose), 2 the
panel is not ready, 3 the panel is and the engine is not. The installer ends
with the same two answers (exit 0 or 3; a panel that is not ready is a failed
step), runs in numbered steps and
names the failed step and the next step. Without a domain the panel's address
is plain HTTP; the installer says so and asks for nothing: set a domain
(`sudo iptvos domain <name>`) before you sign in over a network you do not
trust.

How viewers are spread over the servers, the play domain and its
certificate, catch-up and VOD on the load balancers: see
`docs/stream-engine.md` of the repository.

## 8. Day-to-day features

### Lines and bulk edit

Tick lines (or channels) in the list to get the bulk bar: enable/disable,
extend, connections, expiry date, bouquets (add / remove / replace), owner,
adult mode, delete. Bulk actions run the same checks as single edits – a
reseller is charged its price per line and only sees its own lines and those
of the accounts below it.

### Programme guide (EPG)

*EPG* imports XMLTV guides on a schedule. After
every import, channels without a guide are linked automatically by country
prefix and name ("US: FOX NEWS FHD" → `Fox.News.Channel.HD.us2`); existing
links are never changed automatically (*Settings › General*). *EPG ›
Auto-map* shows a preview of all matches and can also correct wrong ids that
came with a provider playlist.

### Backup sources (failover)

*Channels › Edit › Source › Backup sources* adds up to 10 more URLs per
channel, each with its own provider. When the running source fails or stops
sending data for 15 seconds, the channel restarts with the next source within
a few seconds. A failed source is tried last for 3 minutes; the next start of
the channel uses the main source again. Each backup counts against the
connection limit of *its* provider. The dashboard marks channels that run on a
backup.

### Web player and Enigma2

The web player (`/`) has live TV with favourites, a **TV guide** grid, movies
and series with **continue watching** – positions are stored per line, so a
customer can start on the PC and continue on the phone.

Enigma2 receivers (Dreambox, Vu+, Gigablue …): *Lines › Access* shows an
install command for the receiver (`wget -qO- "…" | sh`, via telnet/SSH). It
installs the line's channels as a bouquet with categories and reloads the
channel list; running it again updates the list. The bouquet uses permanent
links that pick up a fresh stream token on every start.

### More domains on the panel's server (Main)

*Servers › Main › Addresses* takes as many domains as you like: type them into
**Add domains** (commas, spaces or new lines), save, and point each at the
server (an A or AAAA record to an address under *Point DNS here*). The panel
checks the DNS every two minutes; a domain that points here gets its own
certificate from Caddy (Let's Encrypt) and then answers over HTTPS as well.
HTTP always works on every domain, for old MAG boxes. Switch **Certificate
(HTTPS)** off for a domain that should stay HTTP only (no certificate is
requested). Viewers get the domains by the list's order and rules, like a
load balancer's. **Panel here too** opens the admin and reseller panels on that
domain as well; the others serve viewers only. The panel's main address stays
the one of `sudo iptvos domain`. A certificate Caddy cannot get (DNS, port 80
closed) shows as a server error; `sudo iptvos logs caddy` tells why.

### MAG boxes and Smart STB (own portal)

The panel brings its own set-top box portal: live TV with guide, catch-up and
favourites, movies and series with continue watching – made for the remote
control. Set it up like this:

1. *Lines › New MAG line*: enter the box's MAC address (sticker on the box,
   or the MAC shown in the emulator's settings), up to 10 per line. A MAG line
   has no login for apps: M3U, Xtream login, web player and Enigma2 do not
   work with it – only its boxes do.
2. On the box: *Settings › Servers › Portals › Portal 1 URL* =
   `http://panel.example.com/c/` (also works as `…/stalker_portal/c/`).
   In Smart STB: *Settings › Portal* with the same URL and the MAC from step 1.
3. Restart the portal. A new box asks once for its 6-digit **activation code**
   (shown at the device in the line, *Access*); the customer types it with the
   number keys of the remote. From then on the box starts straight away.

How the boxes are protected:

- **No password on the box.** The box gets a session that only works from its
  IP, ends a few minutes after the box is switched off and renews itself.
  Stream links of a box are always bound to its IP.
- **Bound to the box.** At the first sign-in the MAC is bound to the box's
  serial number and hardware ID (*Bind each MAC to its first box*). A copied
  MAC on another box or emulator is refused.
- **One box at a time.** If the same MAC signs in from another place while the
  box is on, the sign-in is refused and you get a "MAC copy suspected"
  notification.
- **Guessing is useless.** Unknown MAC, wrong box and wrong code get the same
  answer after the same delay; 6 failures per IP and hour ban the IP, 5 wrong
  codes lock a device for 30 minutes, and many failures across the server
  raise a "set-top box scan" alarm.
- When a customer replaces the box: *Unbind* at the device – the old box is
  signed out at once and the device gets a new activation code.

*Settings › Set-top boxes* sets the portal's name, accent colour, logo and an
own stylesheet (CSS), so the portal can carry your brand. *Preview* opens it in
the browser (`?mac=…` stands in for the box's MAC, arrow keys, Enter and
Backspace stand in for the remote).

Activation code and binding can be switched off in *Settings › Set-top
boxes* (not recommended).

### Access codes (panel addresses)

Like XUI, the panels live under their own address: the admin panel under a
secret code (the installer creates a random one, e.g. `/k3f9x2m8q1/`), the
reseller panel under `/reseller/` (resellers also register there, at the top
level, in the group of *Settings › General › Group for self-registered
resellers*). Team
accounts sign in only on the admin panel, resellers only on the reseller
panel – a reseller password never opens the admin panel, and without the
code the admin sign-in does not even answer.

*Settings › General › Access codes* (owner only) changes both codes; the old
addresses stop working at once. Forgot the admin code? On the server,
`sudo grep ADMIN_PATH /opt/iptvos/.env` shows the one set at installation (the code stored in the settings wins once changed there).

### Payments (11Pay), shop and customer accounts

Payments go straight to your own wallets through your
[11Pay](https://11pay.co) store – the panel never holds money. *Shop ›
Payments*:

1. In 11Pay open *Developers* and select *Create panel key*.
2. Enter the API address and the `ipk_` key, *Verify and connect*, then
   *Enable 11Pay*. When `PUBLIC_URL` is an https address, the panel registers
   its webhook; it also checks open invoices every minute.
3. Prices: credit packs (tab *Credit packs*) for resellers, and a price plus
   *Offer in the shop and for renewals* on the packages (*Packages*).

What can be paid:

- **Resellers buy credits** – *Buy credits* in the reseller panel. Only
  top-level resellers buy from you; every other account buys from, or gets
  credits from, the account directly above it.
- **Customers renew** their line in the customer area – only lines of the
  operator; customers of resellers renew with their reseller.
- **Shop** (`/shop`) – customers with an account buy any number of lines
  (app login or a MAG line for their box). The line is ready right after the
  payment and appears in the account.

**Customer area** (`/account`): customers sign up with e-mail and password
(with SMTP the e-mail is confirmed first; buying needs a confirmed address)
and see all their lines – status, expiry, access data (M3U, Xtream login or
portal + device code), where the line was used, the IP check and their
payments – and renew them. A line they already have is added with its login.
Customers without an account (e.g. of resellers) sign in with the login of
their line, MAG customers with MAC + device code. *Customers* in the panel
lists the accounts with their lines and payments.

**Manual payments** (*Payments › Setup › Manual payments*): bank transfer,
PayPal, cash … – works with and without 11Pay. The buyer chooses it at checkout (when
both are on) and gets your payment details with the order reference; the
order waits under *Orders* (with a notification) until you mark it *Payment
received*, which delivers it, or cancel it.

**Coupons** (*Payments › Coupons*): percent or fixed discount, for everything
or only credit packs / renewals / the shop, with a maximum number of uses,
an end date and "once per buyer". Buyers enter the code at checkout and see
the new price; a 100 % coupon delivers the order at once without payment.

**Renewal reminders** (*Payments › Setup*): customers with an account get an
e-mail N days before a line expires (default 3), with a link to renew it.

Every payment is delivered exactly once, also if 11Pay reports it twice.
A paid order that cannot be delivered (e.g. the MAC is meanwhile taken)
shows as *Failed* and triggers a notification – deliver it by hand.

### Catch-up (TV archive)

*Channels › Edit › Source › Catch-up* records a channel around the clock and
keeps it for 1–30 days. Customers watch past programmes from the guide: IPTV
apps show them as "catch-up" / "TV archive" (Xtream fields `tv_archive`,
`has_archive`, URLs `/timeshift/…` and `/streaming/timeshift.php`), the web
player lists them under *From the archive*. Watching from the archive counts as
a connection of the line.

Plan for it before switching it on:

- **Provider connections** – an archived channel runs permanently and keeps
  one connection of its provider busy, even when nobody watches.
- **Disk space** – roughly bitrate × 10.8 GB per Mbit/s and day (a 5 Mbit/s
  HD channel needs about 54 GB per day, 380 GB for 7 days). Recordings live in
  `/var/lib/iptvos/recordings`; the channel editor shows how much each channel
  uses. Old recordings are deleted automatically, also when the archive is
  switched off or the channel is deleted.
- Only programmes recorded since the archive was switched on can be watched.

### Notifications

*Settings › Notifications* sends problems and events to **Telegram**,
**e-mail** or a **webhook** (JSON POST, optionally signed with
`X-IPTVOS-Signature: sha256=<HMAC>`). Per channel you choose the events:

| Event | When |
|---|---|
| Server problems | server offline, CPU / memory / disk high, stream server down, EPG or provider errors – and when solved |
| Channel failures | a channel switched to a backup source, or all its sources failed |
| New requests / problem reports | a reseller or customer asked for a title or reported a problem |
| Security | an IP was banned after failed logins |
| Expiring lines | daily at 09:00: lines that expire within 3 days |

Problems are reported only when they last (warnings 5 minutes, critical
problems 2 minutes) and each channel sends at most 10 messages per 10 minutes;
messages held back are counted in the next one. *Send test* checks a channel
right away. Telegram: create a bot with @BotFather, send it a message, enter
its token and your chat ID. E-mail needs sending set up in *Settings ›
E-mail* (any SMTP server; for Resend choose it as provider and enter only
the API key and the sender address).

### Line restrictions

*Lines › Edit › Restrict access* limits a line to IPs / networks
(`203.0.113.7`, `198.51.100.0/24`), countries and apps (parts of the user
agent such as `TiviMate`). Empty fields allow everything. The rules are
checked at login, for the playlist and the API, and IP and country again when
a stream starts. Countries come from the free DB-IP database, downloaded to
`/var/lib/iptvos/core/geoip` and refreshed monthly (IP Geolocation by DB-IP,
CC BY 4.0). Without the database country rules are not enforced.

### Account sharing

Every use of a line is recorded with IP, country and app (*Lines › … › IP
history*). *Settings › Brute force & bans › Account sharing* sets how many IPs
and countries a line may use within 24 hours (default 10 IPs, 2 countries).
Lines over the limit are marked *Shared?* in the line list, reported under
*Notifications › Security* and written to the audit log; with *Disable the
line* they are disabled right away. Mobile users change IPs often – keep the
IP limit generous. The IP history is kept as long as set under *Settings ›
Data & logs* (default 30 days).

### Messages to customers and expiry reminders

*Settings › Playlist & API › Messages to customers*:

- **Message to all lines** – shown by IPTV apps (account info) and as a banner
  in the web player, e.g. for maintenance.
- **Expiry notice** – lines see a notice this many days before they expire
  (default 7).
- **E-mail resellers** – every day at 09:00 each reseller gets the list of
  their lines within the notice period (needs SMTP). *Send reseller reminders
  now* sends it right away.

### Statistics

*Statistics* shows live viewers and lines watching, outgoing bandwidth per
server, data sent, the most watched channels and new lines / credits spent
per day, for the last 24 hours, 7, 30 or 90 days. Values are sampled every
minute and stored every 5 minutes; they are kept as long as set under
*Settings › Data & logs* (default 400 days, about 105,000 small rows per
server and year).

### Team accounts with limited rights

Besides *Owner*, *Admin* and *Viewer* the owner can create **Staff** accounts
(*Accounts › New account › Role: Staff*) and choose per area what they may do:
none, read or edit – lines & packages, channels, movies & series, requests &
reports, live connections, servers, resellers, settings, audit log. Dashboard
and statistics are always visible. The menu only shows what the account may
open, pages without edit rights are read-only, and the server enforces the
same rules for every API call.

### API for shops and billing systems

Every panel account can create **API keys** under *My account › API keys*
(e.g. for WHMCS or an own shop). A key acts as its account: resellers see and
change only their own lines, and creating or extending a line costs credits as
in the panel. Keys can be read-only, are limited to 300 requests per minute,
and every change shows up in the audit log as `user (API: key name)`. Keys
cannot change passwords, 2FA or other keys. *My account › API documentation*
lists the endpoints with ready-to-copy `curl` commands, for example:

```bash
curl -X POST https://panel.example.com/api/admin/lines \
  -H "Authorization: Bearer ipk_…" -H "Content-Type: application/json" \
  -d '{"username":"kunde42","password":"S3cret-pass","package_id":1}'
```

**Webhooks:** *My account › Webhooks* registers URLs that receive events
(`line.created`, `line.extended`, `line.expired`, `order.paid`, …) as signed
JSON (`X-IPTVOS-Signature`, HMAC-SHA256). The API documentation page shows
how to check the signature. Resellers receive only events of their own lines.

### Reseller branding (white label)

A reseller with its own domain shows its own brand to its customers:

1. The reseller needs the permission **Own brand and DNS** (its reseller group
   under *Settings › Reseller groups*, or its own value under *Permissions &
   Prices*). The reseller (or the team) enters the domain as **DNS** of the reseller,
   e.g. `http://tv.reseller-domain.com`, and points the domain (A record) to
   the server's IP.
2. *My account › Branding*: name, logo (PNG/JPEG), colour and a support
   contact.

Under that domain the customer area, shop, web player, MAG portal and the
reseller panel (`/reseller/`) show the reseller's name, logo and colour, and
the playlists of its lines use the domain. Caddy requests a certificate for
it on the first visit, also when the panel has no domain of its own; the core
allows it only for domains of resellers and those under *Settings › Domains*.

### Fingerprint, VPN block and ISP lock

- **Fingerprint** (*Live connections* or *Lines* → *Fingerprint*): burns the
  username, line id or a text into the picture of one line only, to trace a
  restream. Costs about one CPU core while that line watches.
- **VPN / proxy / data centre block** (*Settings › Brute force & bans*):
  built-in detection with the free DB-IP ASN database, or proxycheck.io.
  Single lines can be exempted (*Allow VPN*).
- **ISP lock** (line editor): the line only works from the internet provider
  it was first used from; the lock can be reset.

### Stream health and provider accounts

Running channels are recorded as working, failed starts are counted and dead
channels reported (*Live Streams*, column *Health*). Scheduled checks of idle
channels are off by default (*Settings › General*): every check opens a
provider connection. For Xtream Codes providers the panel reads the provider
line's status, expiry and connections every 5 minutes (*Providers*) and warns
before the line expires or when all its connections are in use.

### Adult content

Every line has an adult mode (*Lines › Edit › Adult content*):

| Mode | Effect |
|---|---|
| Show | adult categories are visible like any other |
| Lock with PIN | the web player hides adult categories until the PIN is entered (per browser tab). IPTV apps use their own parental lock. |
| Hide completely | adult channels are removed from playlist, apps and EPG and cannot be played – enforced on the server |

A category counts as adult when *Categories › Edit › Adult (18+)* is on. The PIN has
4–8 digits; after 5 wrong attempts it is blocked for 15 minutes. Without a PIN
the customer chooses one in the web player. The default for new lines is set
in *Settings › General*.

### 24/7 channels

*24/7 channels* turns movies or series from your library into a looping live
channel with a generated EPG. *Direct* mode plays the files without
re-encoding (low CPU); every file is checked first and unsuitable files
(e.g. HEVC, 10-bit) are skipped. *Transcode* mode accepts every file.

### Audit log and log retention

*Audit log* records every change in the panel and every sign-in: who, what,
when, from which IP. Passwords and keys are never written to it.

*Settings › Data & logs* sets how long logs and histories are kept (audit
log, credit history, downloads, blocklist, requests, reports). Older entries
are deleted automatically every 6 hours; each log can also be emptied by hand.
`0 days` keeps entries forever – not recommended for large panels.

## 9. Security notes

- With a domain the admin panel is HTTPS-only (its pages redirect, its sign-ins
  and API, the WHMCS billing API `/api/v1/` and the shop `/api/shop/` refuse
  plain HTTP: give WHMCS the `https://` address); HTTP stays open for the player API and the streams
  because many IPTV apps and older set-top boxes cannot use HTTPS. Players that
  can (browsers, our apps, anything that reached the panel over HTTPS) are sent
  to HTTPS stream addresses; a line's *Playback address* can force one.
- Without a domain the panel also answers on `https://<its public IP>` with a
  short-lived Let's Encrypt IP certificate Caddy renews by itself
  (`PANEL_IP_CERT=off` in `.env` turns it off); plain HTTP stays its address.
  Players are sent to `https://<ip>` only while Caddy actually holds that
  certificate; a failed issuance is a server error (*Servers › Main*).
- No address sends `Strict-Transport-Security`, and nothing redirects the
  player API, the portal or streams to HTTPS: old MAG boxes keep working on
  `http://`. A box whose portal URL is `https://…` is served too; its stream
  links stay `http://`. If a CDN is in front, do not switch on "Always use
  HTTPS" there.
- Turn on two-factor authentication for every team account.
- *Settings › Brute force & bans*: failed logins per IP are limited and
  offending IPs are banned temporarily.
- `/opt/iptvos/.env`, the pre-update dumps and the backups' passphrase are
  secrets. The backups themselves are encrypted.
- Keep Ubuntu updated: `sudo apt update && sudo apt upgrade` (PostgreSQL,
  Redis and FFmpeg come from Ubuntu; the panel, the agent and Caddy with each
  IPTV OS update).
- Releases are signed: the installer and `iptvos update` refuse files that are
  not signed with the release key.
- The panel runs as the unprivileged user `iptvos` with its own database role
  `iptvos_app` (no superuser). The update jobs it queues run as root but never
  trust its folder: only the update job, a channel name and a version are
  accepted, and only signed releases are installed.
- No path leads from outside into the panel: there is no vendor login, no
  remote database access and no remote control.

## 10. Troubleshooting

| Problem | Check |
|---|---|
| The installer stops at a check | the message names it; `--dry-run` repeats the checks without changing anything |
| Panel does not load | `iptvos status`; `iptvos logs core`; `iptvos logs caddy` |
| No HTTPS certificate | DNS must point to the server and ports 80/443 be reachable; `iptvos logs caddy` |
| Channel does not start | *Channels › Preview*; `iptvos logs agent` |
| Update failed | the previous release was switched back; `iptvos logs core`; the job log on *Maintenance › Updates* |
| Restore says the passphrase is wrong | the passphrase set when the backup was made; nothing was changed, run the restore again |
| Restore stopped at a step | the panel of before is back and runs; the message names the step and what to do, then run the restore again |
| A service does not start | `systemctl status iptvos-<db\|cache\|core\|agent\|web>`; `journalctl -u iptvos-core -n 100` |

## 11. The release layout the installer expects

Releases are GitHub release assets of `IPTVOS/iptvos` (a mirror given with
`--base-url` uses the same paths; it is stored as `UPDATE_URL` in `.env`).

**While the repository is private** these addresses answer only with a login.
The panel's server then reads them through GitHub's API with a **release
token**: a fine-grained GitHub token with *Contents: read* on `IPTVOS/iptvos`
only. It is given as a file, never on the command line, and kept in
`/etc/iptvos/release-token` (root, 0600); it is never printed, logged or put
into a support bundle:

```bash
# the installer is copied to the server by hand while the repository is private
sudo bash install-panel.sh --release-token-file /root/release-token …
sudo iptvos release-token set /root/release-token   # later, or a new token
sudo iptvos release-token status                    # does it read the repository? (the token is not shown)
sudo iptvos release-token clear                     # once the repository is public
```

With the token the installer and `iptvos update` look the release up by its tag
(`v<version>`, `channels`), take the asset by its name and download it with the
token; GitHub's redirect to its storage is followed without the token. The
panel itself never sees the token: when it checks for updates it asks the
host (`iptvos-release-check.path` runs `iptvos release-channels`, at most every
30 seconds), which writes the channel files and their signatures to
`/opt/iptvos/channels`; the panel checks the signatures as before. Without a
token everything reads the public addresses below. The load balancers never
read these addresses (section 5).

| Path (below `https://github.com/IPTVOS/iptvos/releases`) | Content |
|---|---|
| `download/channels/stable`, `download/channels/beta` | first line: the channel's newest version (`2.0.0`, `2.0.0-beta.2`) |
| `download/channels/<channel>.sig` | Ed25519 signature of that file (raw, as `openssl pkeyutl -sign -rawin` writes it) |
| `download/v<version>/SHA256SUMS` | `sha256sum` lines of the release's files |
| `download/v<version>/SHA256SUMS.sig` | Ed25519 signature of `SHA256SUMS` |
| `download/v<version>/iptvos-panel-<version>-linux-<amd64\|arm64>.tar.gz` | the package |

The package holds one folder `iptvos-panel-<version>/` with `VERSION`, `ARCH`
(`amd64` or `arm64`), `EDITION` (`open`), `iptvos` (the host command, `deploy/panel/iptvos`),
`bin/iptv-core`, `bin/iptv-agent`, `bin/iptv-worker`, `bin/caddy`, `install-client.sh`, `fetch-thirdparty.sh`,
`release-signing.pub`, `CHANGELOG.md` and optionally `99-iptvos.conf` (kernel
settings). The signing key's public half is `deploy/release-signing.pub`;
building, signing and publishing releases (`scripts/release.sh`) is described
in [docs/release.md](../../docs/release.md).

The **package with modules** (`iptvos-panel-modules-<version>-linux-<arch>.tar.gz`,
folder `iptvos-panel-modules-<version>/`, `EDITION` `modules`) has the same
layout and is signed with the same key, but it is not published here: IPTV OS
hands it to a linked panel with a module that needs it, and the panel switches
on *Maintenance › Updates* or with `iptvos update --modules`
([docs/modules.md](../../docs/modules.md)).

## Sources in a private network

The panel refuses M3U, EPG, provider and logo addresses that point into
its own network (loopback, LAN, cloud metadata), and follows redirects only to
public addresses. `ALLOW_PRIVATE_SOURCES=1` allows them for local development
(a provider on the LAN); never set it on a production server.
