---
description: "The iptvos command on the panel's server and on load balancers: every command, what it does and the next step it gives."
---

# The iptvos command

On the panel's server (Main) and on every load balancer there is one command
for the operator: `iptvos`. On Main the installer puts it there; on a load
balancer the panel's installer does when it installs or updates the agent
(**Servers › Update agent**). Run it as root: `sudo iptvos …`.

- `sudo iptvos help` lists everything; on Main `sudo iptvos help <group>` shows
  one group (**panel**, **access**, **servers**, **maintenance**,
  **diagnostics**).
- Colours only on a terminal; `NO_COLOR=1` switches them off, and in a pipe or
  a log there are none.
- Most panel commands take `--json` for scripts.
- Every command that changes something says what it did. A secret (a new
  password) is shown once, only when you asked for it.

The commands that concern the panel (accounts, servers, maintenance) ask the
running panel over its local API, with the installation's own token from
`/opt/iptvos/.env` – it is never printed and never on a command line. They need
the panel to run: when it does not, they say `sudo iptvos check`.

---

## 1. Main: the panel

| Command | What it does |
|---|---|
| `iptvos status` | services, health, version, disk |
| `iptvos check [--wait]` | is the panel ready, is the stream engine ready – and the next step if not |
| `iptvos logs [service] [-f]` | logs: core, agent, caddy, db, cache, stream |
| `iptvos restart [service…]`, `stop`, `start` | the services |
| `iptvos update` (`--check`, `--channel beta`, a file, `--modules`, `--open`) | chapter [Backups & updates](./backups-and-updates.md) |
| `iptvos version` | the release |

## 2. Main: access

| Command | What it does |
|---|---|
| `iptvos url` | the addresses: the admin panel with its access path, the reseller panel, the customer area, the status page. Without a domain it says how to reach the panel by the server's IP. |
| `iptvos admin list` | the team's accounts: role, e-mail, 2FA, state, last sign-in |
| `iptvos admin password <user>` | a new random password for a team account (by name or e-mail), shown once. Every session and API key of the account ends. The panel has no "must change at the next sign-in" mark: change it after signing in (your account › Password). |
| `iptvos admin 2fa-off <user>` | two-factor sign-in off (a lost phone): the authenticator app and the passkeys are removed, the sessions end |
| `iptvos admin unlock <user>` | forgets the failed sign-ins counted against the account |
| `iptvos admin unlock <ip>` | forgets the failed sign-ins of the address and lifts its ban (Settings › Temporary bans) |
| `iptvos setup-token` | the token for the first sign-in (until the panel is set up) |
| `iptvos domain <name> [email]` | the panel's domain (HTTPS); `--none` removes it |

## 3. Main: servers

| Command | What it does |
|---|---|
| `iptvos servers` | Main and the load balancers: state (online, away, draining, waiting for enrollment), address, agent version, viewers, ping, errors |
| `iptvos versions` | the panel's version and every server's agent against it, with why one was not updated |
| `iptvos lb update <name>` / `--all` | asks the panel to have the load balancer update itself to the panel's version (its updater, by handover: viewers stay). Never over SSH from Main. A server that cannot – away, no updater yet, busy – says so: **Servers › Update agent** in the panel sets the updater up once. |
| `iptvos cert status` | the certificate Caddy serves for the panel's domain (Caddy renews it by itself) and the stream servers' certificates: the play domain's and those for a server's address, with their end |
| `iptvos cert renew` | reloads Caddy and has the panel check the stream servers' certificates now: those due or failed are renewed |
| `iptvos engine on [address]`, `engine [status\|off]` | the stream engine (chapter [Servers](./servers.md)) |

## 4. Main: maintenance, status page, backups

| Command | What it does |
|---|---|
| `iptvos maintenance list` | the windows: ID, state, start, end, announced from, components, title |
| `iptvos maintenance announce --title T --start "YYYY-MM-DD HH:MM" --minutes N` | schedules a window (times in the server's time zone; `--end` instead of `--minutes`). `--announce now\|1d\|3d\|7d\|"YYYY-MM-DD HH:MM"` (default 3 days ahead), `--text T`, `--components panel,server:4` (default everything), `--broadcast` (the apps' message), `--reseller-read-only` (while it runs, resellers read and change nothing) |
| `iptvos maintenance start <id>` | starts a scheduled window now, with its planned length |
| `iptvos maintenance start --title T [--minutes N]` | a new window at once (default 60 minutes) |
| `iptvos maintenance end [id]` | ends the running window (the only one, or the one named) |
| `iptvos maintenance extend <id> <minutes>` | moves its end |
| `iptvos maintenance cancel <id>` | cancels a window before it began |
| `iptvos status-page on\|off\|status` | the public status page; `status` lists the components with their public state and last check |
| `iptvos backup now` | an encrypted backup now (needs the passphrase from Maintenance › Backups) |
| `iptvos backup list` | the schedule, the passphrase set or not, the backups with date and size |
| `iptvos restore <backup> [--force]` | chapter [Backups & updates](./backups-and-updates.md) |

The components' keys for `--components` are in `sudo iptvos status-page
status --json` (`panel`, `live`, `vod`, `epg`, `shop`, `servers`,
`server:<id>`). The windows are the same as under **Monitor › Incidents ›
Maintenance** (chapter [Status page & maintenance](./status-page.md)).

## 5. Main: diagnostics

| Command | What it does |
|---|---|
| `iptvos doctor` | every check in one run, each with the step to take: the services, the data disk, memory, the clock, the domain's DNS, the panel's certificate, the firewall, the release channel, the stream engine, then the panel's own health page and its open incidents. Exit 1 when something failed. |
| `iptvos firewall status` | whether ufw is on and lets in the panel's ports: 80 (HTTP, certificates), 443 (HTTPS), 8444 (the stream servers' link), 8445 (relays to Main's agent), and whether it lets own encoders in |
| `iptvos firewall encoders on` (or `off`) | lets own encoders in through ufw: 8890/udp (SRT) and 1935/tcp (RTMP), or closes them again. Nothing else opens these ports (chapter **Own encoder**) |
| `iptvos ports [--json]` | what listens on this server, which service it is and whether it is reachable from outside |
| `iptvos support-bundle` | one file `/root/iptvos-support-<time>.tar.gz` (only root may read it) with the version, status, doctor, ports, firewall, the names of the settings in `.env` (no values), the agent's config and the services' last log lines. Passwords, keys, tokens and line logins in stream addresses are removed; the logs still name viewers' IP addresses – send it only to someone you trust. |

---

## 6. On a load balancer

The same name, for what a load balancer has: its agent, its link to the
panel, its updater. Channels, viewers and certificates come from the panel; the
command changes none of that.

| Command | What it does |
|---|---|
| `iptvos status [--json]` | the agent's service, its version, the link to the panel and the panel's version, who it admits, the bridge, viewers, channels, draining, the certificates, ports 80 and 443, the updater |
| `iptvos check` (or `doctor`) | every check with the next step: the agent, the link, versions, the certificate, the ports, the firewall, the disk, the clock, the updater |
| `iptvos logs [-f]` | the agent's log |
| `iptvos restart` | restarts the agent by handover (viewers stay); `--hard`: a real restart (they reconnect) |
| `iptvos update` | updates the agent to the panel's version through its updater (signed release, by handover) and waits for the result. It needs the updater (**Servers › Update agent** sets it up once) and a panel that told its version. |
| `iptvos drain on\|off` | takes no new viewers – the panel sends them to the other servers, those watching stay – or takes them again |
| `iptvos cert status` | the play certificate (names, end) and the link certificate |
| `iptvos cert renew` | says where: the certificates come from the panel (`sudo iptvos cert renew` on Main) |
| `iptvos enroll <code> [--url https://<panel>:8444]` | connects to the panel again with a new code (**Servers** › the server › new code); the address is taken from the last enrollment when there was one |
| `iptvos firewall status` | ufw and ports 80, 443, and whether own encoders are let in |
| `iptvos firewall encoders on` (or `off`) | lets own encoders in through ufw (8890/udp, 1935/tcp), or closes them again |
| `iptvos ports` | what listens on this server |
| `iptvos test <channel>` | the channel's state on this server (`c12` or `12`): running, viewers, its sources; and whether ports 80 and 443 answer. Playing needs the panel's token: test a line's link in the panel. |
| `iptvos support-bundle` | `/root/iptvos-lb-support-<time>.tar.gz`, without keys or tokens |
| `iptvos uninstall [--purge] [--yes]` | removes the agent and its updater; `--purge` its data too. Remove the server in the panel as well. |

A load balancer gets the command when the panel's installer runs there: new
ones with their installation, existing ones with their next **Update agent**
over SSH (an update by its own updater keeps the command it has).
