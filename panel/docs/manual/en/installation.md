---
description: "Install the IPTV OS panel on your own Ubuntu server with one command: requirements, options, the first sign-in and the iptvos command."
---

# Installation

This chapter explains how to install IPTV OS on your own server with one
command, what the installer puts on the server and how you sign in for the
first time. At the end you find the `iptvos` command you use on the server.

The administrator and reseller sign-in screens and footers show **Powered by IPTV OS**.
The link opens the license overview in a new tab. A custom server name or reseller
logo does not replace this credit. The installed release includes `LICENSE` and `NOTICE`
in `/opt/iptvos/current/`.

> The first public version is **2.0.0 Stable**. Future preview releases use the Beta channel.

Streaming starts automatically on a fresh installation. Keep ports 80, 443, 8444 and 8445 available. You can configure your domain and HTTPS after setup.
Adding a domain later keeps the detected streaming address. Use `sudo iptvos engine on <address>` to change the address your load balancers use.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Installer** | The script `install-panel.sh`. It checks the server, installs everything and prints how to sign in. |
| **Release package** | One version of IPTV OS for your server, signed by IPTV OS. |
| **Release channel** | Which versions the server gets: **Stable** or **Beta**. |
| **Setup token** | A one-time secret the installer prints. You need it once, to create the Owner account. |
| **Access code** | The secret part of the panel address, e.g. `http://203.0.113.10/<code>`. |
| **`iptvos`** | The command on the server for status, logs, updates and restores. |

The short version:

> **One command installs the panel, its database and the stream agent on one
> server. At the end it prints the panel address and the setup token.**

---

## 2. What you need

| | Minimum | Recommended |
|---|---|---|
| Operating system | Ubuntu 24.04 LTS (supported) | Ubuntu 26.04 LTS |
| Processor | amd64 (x86-64) or arm64 | – |
| Memory | 2 GB RAM | 4 GB RAM or more |
| Free disk | 20 GB | 40 GB or more |

Also:

- a **fresh server**: nothing else runs on it, in particular no other web server;
- the ports **80** and **443** are free;
- you can sign in as `root` or with `sudo`.

Other systems (other Ubuntu versions, Debian, other distributions) are refused.
A domain is optional: without one the panel answers on the server's IP address
over HTTP.

---

## 3. Install

Sign in to the server and run:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash
```

The installer asks nothing it can decide itself. It works in this order:

1. **Checks the server**: operating system, processor, memory, free disk and
   whether the ports are free. If something does not fit, it stops before it
   changes anything and says why.
2. **Installs the system packages** from Ubuntu: PostgreSQL, Redis, FFmpeg and
   the firewall `ufw`.
3. **Downloads the release package** of the release channel and checks its
   signature against IPTV OS's signing key. A package that is not signed or was
   changed is refused.
4. **Sets up the services** as systemd services on this one server: the panel,
   its PostgreSQL database, Redis, the stream agent and Caddy (the web server
   that gets an HTTPS certificate when you give a domain).
5. **Creates the database** and random secrets (passwords of database and
   Redis, the setup token, the access code). They stay on the server in
   `/opt/iptvos/.env`, readable by `root` only.
6. **Starts everything** and waits until the panel answers. Then it enrolls
   the stream agent with the panel: it appears on the **Servers** page as
   **Main** (chapter [Servers](./servers.md)).
7. **Opens the firewall** for SSH, port 80 and port 443, and for ports 8444
   and 8445, through which load balancers connect to the panel and fetch
   channels. Rules that are already there stay.

At the end it prints:

- the **panel address**, `http://<server address>/<access code>` (with a
  domain `https://<domain>/<access code>`),
- the **setup token**.

> **Important:** The setup token is shown **once**. Copy it now. While no
> Owner account exists, `sudo iptvos setup-token` shows it again.
>
> Apart from the setup page, the token works only on the server itself (for the
> `iptvos` command). Your own programs and WHMCS use a personal API key
> (**My Account** › **API keys**).

### 3.1 Options

Options go after `bash -s --`, e.g.:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --domain panel.example.com --email you@example.com
```

| Option | What it does |
|---|---|
| `--domain NAME` | The panel's domain. Caddy gets an HTTPS certificate for it. The domain's DNS record (A record) must point to this server first. |
| `--email ADDR` | E-mail address for the certificate notices of Let's Encrypt. |
| `--ip ADDRESS` | Optional override for the address load balancers use to reach Main. Streaming starts automatically. For HTTPS, point DNS here and run `sudo iptvos domain <name>` after setup. |
| `--channel stable\|beta` | The release channel. Default: **stable**; while no stable version is published, the installer takes **beta** and says so. |
| `--version V` | Installs exactly this version instead of the channel's newest. |
| `--package FILE` | Installs from a release package you downloaded before, without downloading anything. `SHA256SUMS` and `SHA256SUMS.sig` of the version must lie next to the file; they are checked as for a download. |
| `--restore FILE` | Restores a backup of your panel on this server (section 5). |
| `--no-firewall` | Leaves the firewall alone. |
| `--dry-run` | Only checks the server and shows what it would do. Nothing is changed. |

---

## 4. Sign in for the first time

Open the panel address in your browser. The page **Set up your panel** appears:

1. Enter the **Setup token** from the installer.
2. Choose a **Username**, enter your **E-mail** and a **Password**.
3. Click **Create account and sign in**.

This creates the **Owner** account, the account that may do everything.
How the page works in detail is in [Getting started](./getting-started.md).

---

## 5. Move to a new server (restore)

To move a panel or to bring it back after losing a server, install on the new
server with a backup of the old one (see [Backups](./backups-and-updates.md)):

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup-file
```

Copy the backup file to the new server first (e.g. with `scp`). The installer
asks for the backup's **passphrase**. It installs the panel, loads the database,
the settings and keys and the stored files from the backup and starts. You sign
in with your previous accounts; there is no new setup token to use.

If the domain moves with the panel, point its DNS record to the new server.

---

## 6. Running the installer again

You can run the same command again at any time. It keeps the data, the database
and the secrets, sets up the services again and installs the channel's newest
version (or the same version again). The update channel, a mirror set with
`--base-url` and a package with modules stay as they are. An installation that
stopped halfway is finished this way; what you gave the first time, for example
`--ip` or `--channel`, still counts. If the database of an installed panel is
missing, for example because its disk is not mounted, the installer changes nothing
and says so. The setup token is shown again only while nobody has created the owner
account.

---

## 7. The `iptvos` command

On the server you look after IPTV OS with `iptvos` (as `root` or with `sudo`):

| Command | What it does |
|---|---|
| `iptvos status` | services, health, version, free disk |
| `iptvos logs [service] [-f]` | the logs (e.g. `core`, `agent`, `db`) |
| `iptvos restart [service…]` | restarts everything or single services |
| `iptvos update` | installs the newest version of the release channel |
| `iptvos update --check` | only shows whether a newer version is available |
| `iptvos update --channel beta` | switches the channel and updates |
| `iptvos restore FILE` | restores a backup on this server |
| `iptvos setup-token` | shows the setup token, only while no Owner account exists |
| `iptvos domain NAME [EMAIL]` | sets the domain (HTTPS); `iptvos domain --none` removes it |
| `iptvos check [--wait]` | answers two questions apart: is the panel ready, is the stream engine ready; prints the one next step when one is not (`--wait` waits up to a minute for Main's agent) |
| `iptvos engine on [ADDRESS]` | switches the stream engine on: ADDRESS is the public IP or name under which load balancers reach this server (default: the panel's domain, else this server's own address). It restarts the panel, enrolls the agent of this server as **Main** and checks both; no file is edited |
| `iptvos engine` / `iptvos engine off` | shows the stream engine's state / switches it off |
| `iptvos agent-sync` | brings the stream agent to the panel's version and enrolls it as **Main** if that has not happened yet; install, update and the server itself (when the engine comes on) do this by themselves |

Updates are explained in [Backups & updates](./backups-and-updates.md).

---

## 8. What the installer does not do

- It does **not** ask for a root password and does not store one.
- You need **no account with IPTV OS**.
- It sends **nothing** to IPTV OS. The server only fetches the public release
  channel and the release files, during installation and when you look for
  updates.

---

## 9. Frequently asked questions

**The installer refuses the operating system.**
Install the server with Ubuntu 26.04 (recommended) or 24.04 and start again.

**It says port 80 or 443 is in use.**
Another web server runs on the server. Use a fresh server, or remove the other
web server first.

**I lost the setup token.**
As long as no Owner account exists, run `sudo iptvos setup-token`.

**Can I build IPTV OS myself and install that?**
The installer installs only packages signed by IPTV OS. Installations built
from source are not supported.
