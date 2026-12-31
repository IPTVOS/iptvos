---
description: "Move the IPTV OS panel (Main) to another server step by step: backup, one-time move code, install with --restore, hand-over to the load balancers, DNS and the way back."
---

# Moving Main to another server

This chapter explains how you move your panel – the server IPTV OS calls
**Main** – to a new server: a bigger machine, another data centre, a fresh
Ubuntu. Your lines, resellers, settings and keys come along, your load
balancers follow by themselves and nothing is added or enrolled again.

In the menu you find it under **Maintenance › Move Main** (owner only). The
same steps work on the server's command line with `sudo iptvos move`.

---

## 1. The move in one paragraph

The old Main makes an encrypted backup and a one-time **move code**. You
install the new server with that backup. The new Main then **takes over** with
the code: the old Main checks the code and that the new server holds its keys,
tells its load balancers the new address and stops – no viewers, no changes,
no background work (no e-mails, invoices, downloads or backups). You switch the DNS records and, once everything runs, remove IPTV OS from the
old server.

> **Old Main stays until the new one runs. Take-over with the code. DNS last.**

What moves and what does not:

| Moves with the backup | Stays on the old server |
|---|---|
| The database: lines, resellers, packages, channels, settings, the team | Recordings, catch-up and the VOD library on Main's own disk |
| The panel's secret key, access path and domain | The release token (copy its file yourself, see step 3) |
| The link keys of the stream engine: every load balancer keeps its certificate | The IPTV OS account link (link the new panel again under **Settings › IPTV OS account**) |
| The panel's data folder (logos, storefronts, status clips …) | Main's own stream agent: the new server enrolls its own |

---

## 2. Before you start

You need:

- **A new server** with Ubuntu 26.04 (recommended) or 24.04, at least 2 GB of
  memory, nothing else installed, ports **80, 443, 8444 and 8445** open.
- **Its public IP address.** The old server and every load balancer must reach
  it on port 8444.
- **The backup passphrase** (**Maintenance › Backups**). The wizard asks for it
  to be sure you have it: the new server cannot open the backup without it.
- **SSH access** to both servers as root.

Prepare:

- **Lower the DNS TTL a day ahead.** If the panel's domain or a play domain
  points to the old server, set the TTL of those records to 300 seconds a day
  before the move. Then the switch in step 5 takes effect within minutes.
- **Pick a quiet time and announce it.** Changes made on the old panel after
  the backup do not reach the new one. Announce a maintenance window
  (**Monitor › Incidents › Maintenance**, the button **Announce a maintenance
  window** in the wizard leads there) and make no changes meanwhile – no new
  lines, no orders.

---

## 3. Step by step

Open **Maintenance › Move Main**. The page shows six steps; each card says
**Done**, **Now** or **Later**.

### Step 1 – Prepare

Read the list once more. The box **What viewers notice** tells what the switch
means for viewers (section 5).

### Step 2 – Back up for the move

1. Enter the **New server's IP address** – its public IP, without `http://`
   and without a port.
2. Type the **Backup passphrase**.
3. Click **Make the move backup**.

The panel now shows the **Move code**, for example
`K7QM-2XTA-9WBN-RD4F-HZ6P-3CVE`:

> **Write it down now.** It is shown only this once. It works once, only on
> the new server, for 24 hours. Five wrong tries void it.

The backup is made in the background; when it is done, the card shows its
file with **Download**. It stays under **Maintenance › Backups** as well.

Lost the code, or the 24 hours are over? **Cancel the move…** and make the
move backup again: the old code stops working, the backup stays.

> **The servers stay as they are.** From the move backup until the take-over
> or **Cancel the move…**, the old panel adds, installs, cancels or removes no
> load balancer: the backup holds them as they are, and the new Main takes
> over only those. Should they change all the same, the take-over is refused –
> cancel the move and make the move backup again.

### Step 3 – Install the new server

The card shows two commands, each with **Copy**:

1. **Copy the backup to the new server** – run it on the old server:

   ```bash
   scp /var/lib/iptvos/core/backups/iptvos-20261219-201500-manual.iptvos-backup root@203.0.113.10:/root/
   ```

2. **Install with the backup** – run it on the new server:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --ip 203.0.113.10 --restore /root/iptvos-20261219-201500-manual.iptvos-backup
   ```

The installer asks for the backup passphrase, restores the database, the
settings and the keys, starts the panel and enrolls the new server's own
stream agent. Sign in there with your usual accounts and password.

**While the repository is private** the releases are read with a release
token. The commands then carry it along: the copy command takes
`/etc/iptvos/release-token` with it, the install command gets
`--release-token-file /root/release-token`. The panel never shows the token
itself.

> **Why `--ip`?** The new Main must have its own address for the load
> balancers – the domain still points to the old server until step 5. With
> `--ip` the load balancers connect to the new server's IP and keep doing so
> after the DNS switch.

### Step 4 – Hand over

On the new server run

```bash
sudo iptvos move finish
```

It asks for the move code. (Or sign in to the new panel, open **Maintenance ›
Move Main** there, enter the code under **Move code** and click **Take over**.)

What happens:

1. The new Main connects to the old one on port 8444 with a certificate only
   a server with the panel's keys can make.
2. The old Main checks the code and that the new server answers with its keys.
3. The old Main tells every load balancer the new address. Each checks it
   itself and connects there within seconds – with its old certificate.
4. The old Main switches to **moved**: it takes no viewers and no changes, and
   every page shows **This panel moved to another server** with **Open the new
   panel**.

On the new panel **Maintenance › Move Main** now shows **This panel is the new
Main** and the table **Load balancers**: **Connected** or **Not yet** for each.

**The new Main cannot reach the old one** (a firewall, the old server's port
8444 closed)? On the old panel open **The new Main cannot reach this server?**
in step 4, enter the **New panel's address** and click **Mark as moved…**. The
old Main tells its load balancers the new address all the same and stops.

### Step 5 – Switch DNS

At your DNS provider, set the A record (and AAAA, if you use IPv6) of every
domain that pointed to the old server to the new server's IP:

- the panel's domain (for example `panel.example.com`): the new server gets
  its HTTPS certificate as soon as the record points there;
- play domains that point to Main's own server (**Settings › Streaming**).

The page also lists the DNS records the panel manages at Cloudflare, with the
address each one points to and **Must change** or **Up to date**. The panel does
not change them on its own. On the new panel, open **Settings › Domains**, enter
the new server's IP as **Main server IP** in the **Cloudflare DNS** card and
click **Save**. Then choose **Update DNS record** in the menu of each domain.

Load balancers keep their own addresses; their play domains stay as they are.

### Step 6 – Retire the old server

Keep the old server until the new Main runs, every load balancer shows
**Connected** and the DNS points to the new server. It is your way back
(section 6). Then remove IPTV OS from it:

```bash
sudo iptvos uninstall
```

A final database dump stays in `/root/iptvos-final-<time>/`. On the new panel
**Close the move** removes the note from **Maintenance › Move Main**.

---

## 4. On the command line

Everything the page does also works with `iptvos`:

| Where | Command | What it does |
|---|---|---|
| old Main | `sudo iptvos move start 203.0.113.10` | asks for the backup passphrase, prepares the move, prints the move code once, waits for the backup and prints the commands of step 3 |
| old Main | `sudo iptvos move status` | where the move stands and the next step |
| old Main | `sudo iptvos move cancel` | drops a prepared move; the code stops working |
| new Main | `sudo iptvos move finish` | asks for the move code and takes over |
| old Main | `sudo iptvos move mark-moved https://panel.example.com` | stops the old Main by hand (the new one cannot reach it) |
| load balancer | `sudo iptvos main-address 203.0.113.10` | points the load balancer to the new Main by hand |
| load balancer | `sudo iptvos main-address --show` | the Main address in use |

The passphrase and the move code are typed at the prompt (or come on standard
input), never as arguments: they do not land in the shell history.

---

## 5. What viewers notice

- **Viewers on the load balancers keep playing.** A load balancer that loses
  its Main lets its viewers play on for the **bridge** (**Settings ›
  Streaming**, 5 minutes by default). The switch to the new Main takes seconds.
- **New viewers wait a moment.** A player that starts a stream while the load
  balancers switch gets an error and tries again.
- **Viewers on Main's own server stop.** The old server's stream agent ends
  with the old panel; plan the move for a quiet time.
- **Load balancers with an older agent** (before protocol 24; the check table
  says so) do not follow by themselves. The old Main no longer answers them,
  so their viewers play on for the bridge and then stop, and they take no new
  viewers until you point them to the new Main with
  `sudo iptvos main-address <new IP>`. Update old agents before the move.
- **Players that use the panel's domain** reach the new panel once the DNS
  record has changed and the old TTL has run out. Until then the old panel
  answers them without a stream – that is why the TTL is lowered ahead.

---

## 6. The way back

- **Before the take-over (step 4)** nothing has changed: click **Cancel the
  move…** on the old panel and keep working there. Remove the new server.
- **After the take-over** the new Main is the panel. The old server stays an
  untouched copy of the moment of the backup, read only, until you remove it:
  it takes no changes, sends no e-mails or invoices and runs no downloads,
  backups or other background work; its customer area only says where the
  panel went. `sudo iptvos restore` refuses to restore over it (only
  `--force-moved` does, when the new Main is gone for good).
  Fix problems on the new Main; if it cannot run, install another server from
  the same backup and point the load balancers there with
  `sudo iptvos main-address <its IP>`.

---

## 7. Troubleshooting

| What you see | Why | What to do |
|---|---|---|
| **This is not the backup passphrase.** | The passphrase typed in step 2 is not the one of **Maintenance › Backups**. | Type the right one, or set a new one there – then make the move backup again. |
| `move finish`: **wrong move code** | A typing error. | Type it again; spaces, dashes and case do not matter. After five wrong tries the move is void: cancel it on the old panel and prepare it again. |
| `move finish`: **the old Main cannot be reached** | Port 8444 of the old server is closed for the new one, or the old server is down. | Open the port, or use **Mark as moved…** on the old panel (step 4). If the old server is gone, point every load balancer with `sudo iptvos main-address <new IP>`. |
| `move finish`: **the new Main has this Main's link address** | The new server was installed without `--ip` and uses the domain, which still points to the old one. | On the new server: `sudo iptvos engine on <its IP>`, then `sudo iptvos move finish` again. |
| `move finish`: **the old Main cannot reach the new one** | Port 8444 of the new server is closed for the old one. | Open it (`sudo iptvos firewall status` on the new server) and try again. |
| A load balancer stays **Not yet** | It was offline at the take-over, or its agent is older (it cannot follow by itself; the table says so). | On it: `sudo iptvos main-address <new IP>`. It checks the new Main's keys and connects. |
| `main-address`: **does not hold this server's link CA** | The address leads to a panel that was not restored from your backup. | Check the IP; only a Main restored from your backup is accepted. |
| **A move of Main is prepared. Servers cannot be added …** | The old panel keeps its servers as the move backup holds them. | Finish the move, or **Cancel the move…**, change the servers and make the move backup again. |
| `move finish`: **the stream servers changed after the move's backup** | A load balancer was added, enrolled, cancelled or removed after the backup. | On the old panel **Cancel the move…**, make the move backup again and install the new server with that one. |
| `move finish`: **the new Main's address is not the one entered** | The new server answers at another address than the **New server's IP address** of step 2, or at an internal one. | Install it with `--ip <the address you entered>` (or `sudo iptvos engine on <that address>` there), or cancel the move and enter the right address. |
| The old panel says **This panel moved to another server** | That is the moved mode after the take-over. | Work on the new panel (**Open the new panel**). |

---

## 8. Why nobody can take over your load balancers

- The **move code** is random (120 bits), shown once, valid 24 hours, used
  once; the panel keeps only a hash of it. It belongs to this one move: the
  backup carries the move's number, a later move voids the earlier code.
- The take-over is accepted only from a server that holds the panel's **link
  keys** – they come only with your backup and its passphrase – and only for
  the address you entered in step 2 (or a name that leads to it). An internal
  address (this machine, a private network) counts only when you entered
  exactly that one.
- A load balancer takes a new Main address only when it is **signed** by its
  Main and the new address answers with the **same link keys** it already
  trusts. `iptvos main-address` checks the same. A server with other keys is
  refused, whatever it claims.
