---
description: "Stream servers in IPTV OS 2.0: add, check, update and restart Main and load balancers, and how viewers are spread over them."
---

# Servers and load balancers

The **Servers** page shows the stream servers of your panel: **Main**, the
server the panel itself runs on, and your **load balancers**. Here you add new
load balancers, check that they run and how loaded they are, and update or
restart their agent. The running example: you add a load balancer
"LB Frankfurt" with the IP address `203.0.113.10`.

In the menu the page is under **Monitor › Servers**. It is for the team only
and carries the BETA badge.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Stream server** | A server that delivers channels, catch-up and movies to viewers: Main or a load balancer. |
| **Main** | The server the panel runs on. It delivers to viewers itself, like a load balancer. |
| **Load balancer** | An extra server without a database that only delivers. |
| **Agent** | The program `iptv-agent` on every stream server. It reads the sources, delivers and reports to the panel every 5 seconds. |
| **Enrollment** | The agent signs up with the panel once, with a one-time code. After that it connects with a certificate of its own. |
| **Play address** | The address the panel sends viewers to, e.g. `https://203.0.113.10`. |
| **Play certificate** | An HTTPS certificate for your **play domain** that the panel obtains and sends to every stream server. |

In short:

> **A load balancer needs its IP address, the fingerprint of its SSH key and
> the root password. The panel installs the rest and does not keep the
> password.**

---

## 2. The page

"This panel's server (Main) and your load balancers. Open a server to see what
runs on it." At the top four tiles of one height:

| Tile | Content |
|---|---|
| **Servers online** | Connected servers of all, e.g. "3 / 5"; below it how many are not connected ("2 not connected"). |
| **Viewers** | Viewers on every server now. |
| **Sending** | What all servers send per second; below it the share of their network cards' total speed ("16% of 2.1 Gbit/s card capacity"), or "card speeds not set". |
| **Need attention** | Online servers with a load from 80 %, a slow ping (150 ms or more), an agent older than the panel or a drain, every server that is not connected, Main while its agent is not enrolled, and every server with an error (section 2.2). A load balancer you just added only waits for its installation and does not count. "all servers fine" appears only while the dashboard names no server problem either; otherwise "problems on the dashboard: {n}" leads there. |

Below them the table. Above it: the search (**Search name, address or country**:
name, host, any address or a country code such as "DE"), the status filter
**All**, **Online**, **Needs attention**, **Not connected** with their counts,
two icons for **Comfortable** and **Compact** rows (your browser keeps the choice) and **Live**
with the age of the figures ("updated 4 s ago") and a button that pauses and
resumes the updates. The page reloads every 5 seconds; while it gets no answer,
the line turns amber ("no update for 23 s").

| Column | Content |
|---|---|
| (grip) | Drag a row to change the order (section 2.1). |
| **Server** | A dot for the state (pointing at it shows the word, see below), the name, and below it "Load balancer" (Main: "This panel's server") or, when the server is not connected, its state ("Waiting for enrollment"); then the host when it is not the address in **IP address** (the SSH host, else the host of the play address). A server with **Preferred viewers** names them there too ("prefers DE, AT", "only AS64500"; section 6.2). An amber warning mark after the name means the server needs attention; pointing at it lists why ("Needs attention: CPU, Disk /srv 97 % full"). The mark is red when one of its errors is critical (section 2.2). |
| **IP address** | The server's first public address, with "+{n}" when it has more; below it the flag and the country code (pointing at the code shows the country's name), or "private" for an address only reachable inside its network. Pointing at the cell lists every address. A server that has not reported its addresses shows its SSH host, else the host of its play address. |
| **Viewers** | Viewers on this server, of channels, catch-up, movies and episodes; other servers that pull channels from it do not count; a bar against **Max viewers** and "of {max}" below, or "no limit". |
| **Network** | "↑ {sent} ↓ {received}" per second (M: Mbit/s, G: Gbit/s); a bar against the **Network card speed** and "{share}% · {speed}" below, or "card speed not set". |
| **CPU**, **RAM** | A ring and the share in percent. Pointing at it shows the cores or the memory ("3.1 GB / 11.7 GB"). |
| **Ping** | The round trip from the panel to the server over its control connection, e.g. "0.5 ms". |
| **Agent** | The agent's version; **Behind** when it is older than the panel (wide screens, from 1536 px). |
| **Channels** | Channels running on this server now (from 1536 px). |
| **Uptime** | How long the server has been running (from 1536 px). |
| **Viewers · 1 h** | The last hour as a small line, one point per minute; the header switches between **Viewers · 1 h** and **Sending · 1 h**. Pointing at the line shows the minute's figure. |

Rings and bars are blue, amber from 80 % and red from 95 %; the figure stays
beside them. Ping is amber from 150 ms and red from 400 ms. The figures come
from the server's last report: CPU, RAM, network and uptime from agents with
protocol 17 or newer, the addresses from 18, ping from 19. An older agent, and a
server that is not connected, shows "–" there.

Pointing at a row shows **Open settings…** as a button at its end; **…** opens
the server actions (section 5). A click on a row opens the server's page
(section 6). The table shows 10 servers per page; **Rows per page** offers 10,
25 and 50. On a phone every server is a card with the same figures, and **Show
{n} more** loads the next ones.

The addresses are the one the server's connection to the panel comes from and
those of its network interfaces. The country comes from the panel's GeoIP
database (DB-IP), the one **Live Connections** uses; a private address has none.

The **states** (the dot's word):

| State | Meaning |
|---|---|
| **Connected** | The agent is connected and reports (green dot). |
| **Away** | The server is enrolled, but its connection to the panel is gone (red). |
| **Waiting for enrollment** | A load balancer whose agent has not signed up yet (blue). |
| **Waiting for its agent** | Main, whose agent has not signed up yet (section 3; blue). |
| **Agent too old (update it)** | The agent is too old for the panel. Use **Update agent…** (section 5; amber). |
| **Draining** | The server takes no new viewers; viewers already watching go on. You turned on **Drain: stop new viewers** on its page (section 6.2), or its agent is restarting or updating (amber). |
| **Cancelled** | The panel no longer accepts this server (grey). |

Without any server the page says "No stream servers yet" with the button **Add
load balancer**; when the search or filter matches nothing, "No server matches"
with **Clear search and filter**.

### 2.2 Errors

Every error the panel sees of a server shows in four places: the warning mark
on its row, the list **Problems** at the top of its page (section 6), the
dashboard's problem list and an incident under **Incidents** with its
notifications (chapter [Incidents & restream](./incidents-and-restream.md)).
The incident closes by itself when the error ends. Nothing stays only in a log
file.

| Error | When | Next step on the server's page |
|---|---|---|
| **Not connected** | The agent's connection to the panel has been gone for 30 seconds (an agent's handover reconnects at once). | Check that the server is on, its agent runs (`systemctl status iptvos-agent`) and it reaches the panel's control port. |
| **Update needed: agent {version}, panel {panel}** | The agent is older than the panel and is not updated by itself; the reason is below it (section 10). | **Update agent…** (over SSH). |
| **Agent update failed** | Its update failed, by itself or with **Update agent…**; the server's or the network's message is below it. | Fix the cause, then **Update agent…**; the panel does not try this version again by itself. |
| **Certificate not obtained ({names})** | The CA could not check the server and its certificate runs out within 21 days (or it has none). | Open port 80 in the server's and the provider's firewall; the panel tries again every hour. |
| **Certificate runs out in {n} days** | Less than a quarter of the certificate's life is left (21 days of 90, under two days of a short-lived one). | The panel renews it by itself; when this stays, look at the certificate's error and port 80. |
| **Disk {mount} {n} % full** | A disk is 95 % full, the recordings disk stopped, or the movie disk is 97 % full. | Free space, or move recordings and movies to a larger disk. |
| **{n} channels without a working source here** | Channels on this server whose sources fail (no incident of its own: the channels' notifications cover it). | **Processes** tab or **Channels › Down**. |
| **Relays to {server} do not connect** | Three attempts in a row to read channels from another server did not reach it. | Check that this server reaches the other one on its relay port. |
| **Play port {address} not reachable from the panel** | The panel checks every two minutes from outside whether it reaches the server's play port; two failures in a row. | Open the port in the server's and the provider's firewall; check the play address. |
| **High network usage: {n} % of its {speed} Mbit/s network card** | The server sends or receives 95 % of its **Network card speed** or more (warning on its page and the dashboard, no incident). New viewers still come in. | Move some channels' source to another server, add a server, or ask your provider for a faster port. |
| **Processor busy: {n} %** | The processor was at 90 % or more on average and has not dropped below 80 % for at least ten minutes (warning on its page and the dashboard, no incident; for Main the dashboard has its own). | Move some channels' source to another server, add a server, or take one with more cores. Converting films also uses the processor. |
| **Memory almost full: {n} %** | The same for the memory. Without free memory the system stops programs. | Move some channels to another server, add a server, or give this one more memory. |
| **The link to the panel dropped {n} times in the last hour** | The server's connection to the panel broke three times or more within an hour (warning). | Check the network between the server and the panel (packet loss, a firewall that closes idle connections, the provider's status page). Without the panel the server takes no new viewers. |
| **Clock off by {n} seconds** | The server's clock differs from the panel's over its last ten reports: behind by 1.5 seconds or ahead by 5 (critical from 2 seconds behind or 20 ahead). Viewers are then turned away with a working channel. | `timedatectl set-ntp true` on the server. When several servers show it, check the clock of the panel's own server. |

A play domain's certificate that cannot be renewed stays one incident for all
servers ("The play certificate for … could not be renewed"), not one per server.

### 2.3 The certificate

Viewers reach a load balancer over HTTPS when a certificate names its address:

- **The play domain's certificate**: with a play domain (**Settings ›
  Streaming**, section 8) every server gets that one.
- **A certificate for its IP address**: without a play domain, a load balancer
  added by a public IP address gets a certificate for that address from Let's
  Encrypt (its short-lived profile, about six days). The panel obtains it
  through the server alone (the check comes on its port 80), renews it when half
  of it is left and sends it to the server. Its port 443 then serves
  `https://{address}`. The play address stays as you set it: plain HTTP on port
  80 stays for older set-top boxes; set the play address to `https://…` on the
  **Settings** tab when your players can do HTTPS.

The server's page shows the certificate in the card **Certificate**: which one,
its names, its state (**Valid**, **Waiting**, **Failed**), the issuer, when it
was issued, when it expires, the last attempt, the error, and **Served now**:
what the agent reports it serves (agents of protocol 20).

### 2.1 The order

The servers stand in your order. Drag a row by its grip, or use **Move to top**,
**Move up**, **Move down** or **Move to bottom** in its **…** menu. The order is
saved at once. While a column sorts the table, or a search or filter narrows
it, the order cannot be changed (pointing at a grip says why). A new server is added at the end.

The viewer distribution and the play certificate are under **Settings ›
Streaming** (section 8). The movie files on the stream servers are on the
**Libraries** page (section 9).

---

## 3. Main: the panel's own server

You do not add Main. The installer and every update on the server (chapter
[Installation](./installation.md)) enroll the agent of the panel's server by
themselves, and so does the server whenever the stream engine is switched on
later (`sudo iptvos engine on`, `sudo iptvos domain`). Until then Main shows
**Waiting for its agent**, and the dashboard says: "The stream agent on the
panel's own server ({server}) is not connected: run sudo iptvos check on the
panel server, it names the next step". `sudo iptvos check` answers two
questions apart, is the panel ready and is the stream engine ready, and prints
the one next step when one of them is not.

Streaming starts automatically on a fresh install. The installer uses the server’s local route unless you supply a domain or an address. Behind NAT, check that your load balancers can reach Main on port 8444. To override the address, run `sudo iptvos engine on <reachable-address>`.

Main is one of the stream servers, as in XUI: a channel's server list can
name it like any load balancer, and a server carries a channel exactly when the
list names it. There is no switch that takes Main out, no default and no
fallback, and no file moves by itself. Every live channel names at least one
server: the channel editor, a provider's channel, a 24/7 channel and the M3U
import ask for the servers (on an install with Main only, Main is ticked in the
form), and none of them saves a channel without one. A channel left without a
server – an older one, an import from before, its only server removed – is
**No server**: it does not run, the dashboard and the incidents say so, and
**Live Streams** filters them (the issue filter **No server**) so you give them servers
with the bulk action **Servers**, or one by one in the channel. Removing a
server names the channels that run only on it first.

Main delivers like a load balancer: live channels,
catch-up and movies. Viewers come through the panel's address; Caddy, the panel's web server, passes them to
the agent. For the load balancers the installer opens two ports: **8444** (the
agents' connection to the panel) and **8445** (load balancers fetch channels
and movies from Main there).

The **Server actions** menu of Main has **Open settings…** and, for an agent
with protocol 17 or newer, **Restart agent…** (section 5). **Open settings…**
opens the **Settings** tab of Main's page (section 6.2); there Main's fields
say:

| Field | Effect |
|---|---|
| **Name** | The name in the lists. |
| **Play address** | "Empty: the panel's address. Caddy on this server forwards the viewers to its stream agent." |
| **Relay address (optional)** | "Empty: the panel's link address, port 8445 (the load balancers pull relays from there)." |
| **Max viewers** | "New viewers are spread by free capacity. 0: no limit." |

> **Panel behind a CDN:** When the panel's address goes through a CDN proxy,
> Main takes no viewers until you enter a **Play address** that does not go
> through the proxy.

An install with Main only is a complete panel: once Main's agent has enrolled,
viewers go to it.

---

## 4. Adding a load balancer

You need:

- a fresh server with **Ubuntu 24.04 or 26.04** (amd64 or arm64) that does
  not run an IPTV OS panel;
- the **root password**, and the server allows root to log in with a password;
- the **SHA256 fingerprint of the server's SSH key**, read in the server's
  console at your hosting provider (see "The fingerprint" below);
- the server's SSH port, reachable from the panel;
- the server must reach the panel's port **8444**, and its ports **80** and
  **443** must be open for viewers and for the certificate check.

This is how it goes for "LB Frankfurt":

1. **Monitor › Servers**, **Add load balancer**.
2. **IP address or host name**: `203.0.113.10`.
3. **SSH port**: default `22`.
4. **SSH fingerprint of the server (SHA256)**: the fingerprint from the
   server's console, e.g. `SHA256:` followed by 43 characters. You may paste
   the whole line the console printed; the field takes the fingerprint out of
   it. **Install** stays grey until the fingerprint is complete.
5. **Root password**: "Used once for this install and not saved anywhere."
6. **Name (optional)**: `LB Frankfurt`. Empty means: the server's host name.
7. **Install**.

### The fingerprint

The fingerprint tells the panel which server it is talking to. The panel
compares it with the key the server shows **before** it sends the password. If
the key is another one, the panel sends nothing: no password, no command.

In the window, **Where do I find the fingerprint?** shows the steps:

1. "Open the server's console on your hosting provider's website (often called Console, VNC or KVM) and log in there. Do not use an SSH program for this."
2. "Run this command:"
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`
3. "Copy the part that starts with “SHA256:” up to the next space and paste it into the field above."

> **Read it in the console, not over SSH.** "Why the console: it is a second way to the server that does not go over SSH. A fingerprint read over SSH comes from whoever answers on that address, which is what the panel is about to check."

The panel never fills the field in for you and never shows a key the server
offered as a value to copy: the fingerprint must come from you.

The window now shows the steps; an icon next to each step shows whether it is
waiting, running, done, not needed or failed:

| Step | What happens |
|---|---|
| **Log in over SSH** | The panel compares the server's key with your fingerprint, then logs in as root and saves the key: "Server key {fp} – checked and saved; later logins must show the same key." |
| **Check the system** | Ubuntu 24.04 or 26.04, amd64 or arm64, no panel on the server. |
| **Download the agent (signed release)** | The server downloads the agent from the release that matches your panel's version and checks the IPTV OS signature. |
| **Install the agent and its service** | Agent and workers as a systemd service, plus FFmpeg, a library for movies with its Watch Folders and a directory for recordings, on the disk with the most free space. |
| **Register with this panel** | The agent signs up with a one-time code. |
| **Start the agent** | The service starts. |
| **Wait until it connects** | Up to 2 minutes. |

When the firewall `ufw` is active on the server, the install opens ports 80
and 443 there. At the end it says "The load balancer is installed and
connected." The whole install may take at most 30 minutes. **Cancel install**
stops it before that.

The new load balancer gets the play address `https://` and its IP address,
here `https://203.0.113.10`. If you have a name for it, enter it on the
server's page, tab **Settings** (section 6.2).

> **The password:** The panel uses it for this one login only. It does not
> save it and writes it to no log. For **Update agent…** you enter it again.

### When it does not work

When a step fails, the window says why. If the agent had not registered yet,
the server leaves the list again.
**Try again** goes back to the form.

| Message | What you do |
|---|---|
| "The root password for {host} is wrong, or the server does not allow root to log in with a password." | Check the password; at your provider, allow root to log in with a password. |
| "Cannot reach {host} on port {port}: …" | Check the address, the SSH port and the firewall. |
| "The server at {host} shows another SSH key than the fingerprint you entered. Nothing was sent to it: no password, no command. …" | Compare the fingerprint with the server's console again. Below the message the panel names the kind of key the server offered and the command for it ("The server offered its {kind} key. Read that key's fingerprint in the console: ssh-keygen -lf /etc/ssh/{file}"). If the fingerprint is right in the console, stop: someone else may be answering on this address. |
| "This is an MD5 fingerprint. …" / "The fingerprint is not complete: …" / "This is not a SHA256 fingerprint. …" / "This holds more than one fingerprint. …" (under the field) | Paste the SHA256 fingerprint of one key: `SHA256:` and 43 characters. |
| "The server shows another SSH key than the one saved for it. Nothing was sent to it: no password, no command. …" | If you reinstalled the server, remove it and add it again with its new fingerprint. Otherwise stop: someone else may be answering. |
| "This server's entry changed while the install ran: …" | Someone removed the server, or a key was saved for it, while the install ran. Open **Monitor › Servers** again and repeat the install if it is still needed. |
| "This system is not supported. …" | Reinstall the server with Ubuntu 24.04 or 26.04. |
| "An IPTV OS panel is installed on this server. …" | Use a separate server for the load balancer. |
| "The server cannot download the release. …" | Check the server's internet connection and DNS. |
| "This panel's release is not published on the release server yet." | Try again later. |
| "The agent could not register with this panel. …" / "The agent runs but has not connected to this panel. …" | The server must reach the panel's port 8444 (the panel's firewall and the provider's). |

A downloaded release with a wrong signature or a damaged package is not
installed.

### Without SSH: the install command

When the panel cannot reach the server over SSH, click "Can't reach it over
SSH? Use the install command" in the window:

1. Enter **IP address or host name** and **Name (optional)**.
2. **Make the command**.
3. Copy the **Enrollment command** with **Copy** and run it as root on the
   server. It installs the stream agent in the panel's version, connects the
   server to the panel and starts it. The server must reach the panel's port
   **8444**.

If the command begins with `iptv-agent enroll`, the panel has no release files
for load balancers. This command only connects a server on which the agent is
already installed.

The code in it works only once and expires after 24 hours. It is not shown
again; a new one is **Install command…** on the server's row. The panel does
not update a server added this way over SSH.

---

## 5. Server actions

The **Server actions** menu (three dots) of a row; the same actions are under
**More** at the top of a server's page:

| Action | What it does |
|---|---|
| **Open settings…** | Only in the row: opens the server's page on its **Settings** tab (section 6.2). |
| **Update agent…** | Only for load balancers installed over SSH. The panel logs in again with the root password you enter, checks the saved server key before it sends the password, and brings the agent to your panel's release. Viewers stay connected. A saved key is never replaced here; for a server without one the panel takes the key the server shows now. If you enter its fingerprint first, the panel checks the key before it sends the password. |
| **Install command…** | Only for servers added with the command: a new enrollment command with a new one-time code. |
| **Restart agent…** | Only for a connected server whose agent has protocol 17 or newer, Main included. It asks "Restart the agent on {name}?": "A new agent process takes over, as with an update. Viewers keep watching; some over HTTPS may reconnect once." Then it says "The agent on {name} restarts." |
| **Remove…** | Only for load balancers. "Its viewers and channels stop at once and the panel no longer accepts it. To use it again, add it again." The panel uninstalls nothing on the server itself. |

### Example: "LB Frankfurt" under a name

At your DNS provider you pointed `lb1.example.com` to `203.0.113.10`.

1. **Server actions › Open settings…** on "LB Frankfurt".
2. **Play address**: `https://lb1.example.com`.
3. **Max viewers**: `800`.
4. **Save**.

New viewers now go to `https://lb1.example.com`. The server gets the
certificate for this name through the play certificate (chapter
[Settings](./settings.md), section 6.3).

---

## 6. A server's page

A click on a server's row opens its page. At the top are its name, its state,
"Load balancer" (Main: "Main · This panel's server", or "This panel's server ·
no viewers" while it serves none) with its host when that is
not one of its addresses, and **More** with the server actions (section 5).
Below them:

| Fact | Content |
|---|---|
| **IP addresses** | Up to three addresses, each with its flag and country code or "private"; "+{n} more" for the rest. |
| **Channels** | Channels running on the server now. |
| **Last report** | When its agent last reported. |

When the server has errors, the list **Problems** follows (section 2.2):
each one with since when, what the server, the CA or the network said, and
**Next step:**; an update error has **Update agent…** beside it.

A connected server then shows six tiles of one height, the same figures as the
list: **Viewers** (of {max}, with its bar), **Network** (↑ sent, ↓ received, its
bar against the network card), **CPU** (ring and cores), **RAM** (ring and
memory used / total), **Ping** ("panel ↔ server"; "needs a newer agent" for an
agent before protocol 19) and **Agent** (version, **Behind** when older than the
panel, "up {time}").

When the server is not connected, the page says "This server is away. Its last
report came {when}." A load balancer that has not signed up yet says "This
server's agent has not signed up yet. Its numbers appear once it connects.";
Main says "The agent on the panel's server has not signed up yet. It does so by
itself within a minute; if this stays, run sudo iptvos check on the panel's
server." The page reloads every 5 seconds and
has three tabs.

### 6.1 Overview

**Resource usage**: "The last 24 hours, one point per minute." Four charts:
**CPU**, **RAM**, **Disk (fullest)** and **Network** (**Sent** and
**Received**), each with its value now at the top right. Pointing at a chart
shows the minute's values. The panel keeps a server's load per minute for a
day. A server without data yet shows "No usage recorded yet"; an agent older
than protocol 17 "Its agent (protocol {n}) does not report the server's load.
Update it to see the charts here."

When a **Network card speed** is set (section 6.2) and the server uses more than
90 % of it (sent or received), a faint line below the charts says: "Uses {pct} % of its {n} Mbit/s
network card. Consider moving channels' source to another server." From 95 %
it is also an error (section 2.2). Viewers are not limited by it.

Below the charts the panel sums up the day, once it has data for 20 hours: "There
is room" or "Little room left". It takes the processor and the memory, leaves out
the busiest 5 % of the minutes and names the part that was used more. From 85 % it is "Little room left", with what
you can do. The time of the most viewers at once is beside it.

Beside the charts, the card **Certificate** (section 2.3).

**Channels on this server** ("The channels this server carries now and how it
gets each one.") lists the channels by name with **Gets it from**: **The
provider** (it is the channel's source server, or every server with **Several
source servers**), the name of the server it pulls from, or **The provider (its
server is not reachable)** (section 7); **Catch-up** shows **Records** where the
server records the channel. A click opens the channel.

**Link to the panel** ("Without the panel a server lets nobody new in; its
viewers end after the time set in Settings › Streaming."): **Drops in the last
hour** (amber from 3, then it is also an error, section 2.2), **Connected
since**, **Last report**, **Ping**, **Slowest relay connect** (the slowest
connection to the servers it pulls channels from) and **Last drop**.

**Transcoding** ("What this server converts with, what its conversions take now,
and how much they may take."), not on a proxy server:

- **Graphics cards**: when its agent starts, the server looks for graphics
  cards with a short test encode ("The server is looking for graphics cards
  with a short test encode."). For **NVIDIA (NVENC)**, **Intel Quick Sync** and
  **VAAPI** it shows the codecs the card encoded (**H.264**, **H.265**), the
  **Card**, its **Driver**, the **Sessions in use** ("{n} of {max}" when the
  driver limits them, and "{n} with other programs" when other programs use the
  card too) and the **Card load**. A card that is there but cannot be used
  shows **Not available** and "Not available, because: …" with the reason, for
  example a driver that is not installed or an FFmpeg without the encoder.
  "No graphics card found. The processor converts." is the normal case on a
  server without one. A channel that starts while the server still looks waits
  for the answer, eight seconds at most, and only on a server that has a card.
  The server keeps the cards it can use for as long as its FFmpeg, its cards
  and their drivers stay the same: after an agent update it knows them at once.
- **Now**: the **Processor share of transcoding** ("{pct} % of all cores ·
  limit {limit} %"), the **Channels being converted** and, when there are any,
  those **Passed on unconverted** and the **Lower qualities being made** (with a
  limit set, also **Together against the limit**). Below, each converted channel and
  each lower quality (with its size) with who converts it and its share of the
  processor; a click opens the channel.
- **Channels converted at once, at most** (0: no limit) and **Processor share
  for transcoding, at most** (0: the default, 80 %; otherwise 10 to 100): no
  new conversion starts above them, so the channels the server only passes on
  keep their share. A channel over a limit is passed on as its source sends it
  and says so. The share is of the cores the server may use (in a container:
  of its quota). A conversion that starts counts with an estimate from its
  picture size, frame rate and codec until the server has measured it, so
  channels that start together do not pass the limit together. When the
  conversions take more than the share for half a minute, the server first
  leaves out lower qualities and then passes on the channel that started last, one
  at a time; it is converted again when it
  next starts and there is room. Conversions also run at a lower priority than everything else
  the server does. **Save** applies the limits at once.

What a server needs for a graphics card: the card's driver (for NVIDIA the
proprietary driver with its encode library; for Intel and AMD the VAAPI driver
of the card) and an FFmpeg that has the encoder (`h264_nvenc`, `hevc_nvenc`,
`h264_qsv`, `hevc_qsv`, `h264_vaapi`, `hevc_vaapi`). The stream servers use the
FFmpeg of Ubuntu's own package; when it lacks an encoder, the card says so by
name. The installer installs no drivers. After installing a driver, restart the
agent on the server (`systemctl restart iptvos-agent`): it looks again.

**Disks and storage** shows each disk of the server with its mount point and
"{used} of {total}", then the **Movie library** (or the **Movie cache** of a
server that only caches movies) and the **Recordings** disk with how full it is,
what is free and "channels recorded: {n}". A bar turns amber at 80 % and red at
100 %.

### 6.2 Settings

The card **Server settings** ("Name, addresses and limits of this server. New
viewers follow them at once."):

| Field | Effect |
|---|---|
| **Name** | The name in the lists. |
| **Play address** | "Where viewers are sent: https:// and the server's name (and port when it is not 443), without a path." (Main: section 3.) |
| **Relay address (optional)** | "host:port where the other stream servers pull channels from this one. Empty: the play address's host and port." |
| **Max viewers** | "New viewers are spread by free capacity. 0: no limit." Counts viewers of channels, catch-up, movies and episodes. |
| **Max bandwidth** | Mbit/s. "While the server sends this much, it takes no new viewers. 0: no limit." This holds for channels, catch-up, movies and episodes; who already watches a title or catch-up there can still seek. |
| **Network card speed** | Mbit/s. "Leave empty to use the speed the server detects. Above 95 % of it the dashboard warns; viewers are not limited by it." Below it the detected speed; **Ignore** drops a detected speed (no network bar, no warning), **Use detected** empties the field. |

**Save** is active only when something changed; **Discard** takes the changes
back. Afterwards it says "Server settings saved."

The card **New viewers** has the switch **Drain: stop new viewers**: "New
viewers go to the channel's other servers; viewers already watching here go on.
For maintenance: wait until Viewers is 0." It takes effect at once ("{name}
takes no new viewers." / "{name} takes new viewers again.") and the status shows
**Draining**. A drained server also takes no new catch-up viewers (catch-up held
only on it is not available meanwhile), and the next server in a channel's server tree
takes over as its source server; the drained server keeps its channels for the
viewers it still has. While its agent drains by itself for a restart or an update, the
card says "Its agent drains on its own now (a restart or update)."

The card **Its channels** has the button **Move its channels to…**: it "puts
another server in this one's place in every channel's server list", before you
take the server away or when it is full. Choose the other server under **Move
to**. Nothing changes yet: the window lists "{n} channel(s) will move:" and, if
there are any, "{n} channel(s) stay on this server:" with the reason for each:

| Reason | Meaning |
|---|---|
| "its files are on this server" | A custom 24/7 channel whose files are on this server and not on the other one. |
| "the other server's agent is too old for its source or its fixed times" | Update the other server first (section 10). |
| "its server list would not be valid with the other server; edit it on the channel" | The channel's list would not be one the channel editor saves, for example because it names a server that was cancelled. Correct the list on the channel's page, then move again. |

Above the lists the window warns when "The other server is not connected right
now. The channels that move do not run until it is back.", and it counts the
channels whose catch-up recordings are on this server: the recordings stay
here and cannot be watched from the other server, which starts recording anew.
Channels with a **Minute Delay** among them follow the delay's fallback until
the other server has recorded as long as the delay.

**Move {n}** does it, in one step: every channel of the list moves, or none
does. If somebody edited the servers of one of these channels after the window
read them, nothing moves ("Nothing was moved: the servers of one of these
channels were changed in the meantime. Check the list again.") and the window
reads the list again. The message afterwards says how many moved and how many
stay. In each list the other server gets the same position, so
it holds the source where this one did, and the servers that pulled from this
one pull from it. If the other server was in a channel's list already, it is
there once. A server the channel records on or makes its preview picture on is
replaced there too. Running channels start anew on the other server; catch-up
recorded on this server does not move with them. To see a server's channels
beforehand: **Mass Edit › Streams**, filter **Server**.

The card **SSH** shows the **Host**, the **SSH port** and the **Host key**, the
SHA256 fingerprint of the key the panel checked against your fingerprint and
saved at its first login (section 4).
You cannot change them here. A server added with the install command shows
"Added with the install command: the panel has no SSH access to it."

#### Preferred viewers

The card **Preferred viewers** below says which viewers this server is for, by
the country or the provider of their address. The panel looks both up in its
GeoIP databases. **Takes** has three choices:

| Choice | Effect |
|---|---|
| **Everybody** | No rule (default): the viewer distribution alone decides. |
| **Prefer** | "Viewers from there come here first while the server has room, else they go to another. Everyone else comes only when no other server can take them." |
| **Only** | "Viewers from there come here first, nobody else does: what runs only on such servers does not play for others. Catch-up and Minute Delay recorded here play for everyone." |

With **Prefer** or **Only** you name at least one of the two, up to 50 each:

- **Countries**: choose them from the list.
- **Providers (AS numbers)**: the numbers of their networks, separated by commas,
  for example `AS64500, AS64501`. **Check an IP** (chapter
  [Security](./security.md)) shows the number of any address.

A viewer fits when one of them is his. Section 7 shows the order in which the
servers are asked. Example: "LB Frankfurt" prefers Germany and Austria, "LB
Istanbul" prefers Türkiye. A viewer from Vienna gets Frankfurt, and Istanbul only
when Frankfurt is full or away.

Good to know:

- An address the GeoIP database does not know (a device in your own network, for
  example) fits no rule.
- While a GeoIP database is not loaded, the card says so, and the rule locks
  nobody out: **Only** then also takes viewers no other server can take.
- A movie or an episode follows the rule as well. A title of a playlist that none
  of its servers may play for a viewer is passed on by the panel itself.
- Viewers already watching stay where they are. Staff previews ignore the rule.
- A proxy server has no such card: the rule of the stream server behind it counts.

### 6.3 Processes

"What runs on this server now: its channels, its processes and its imports.
Updated every 5 seconds." The number next to the tab is the channels running.

At the top are four tiles: **Viewers** (with "Channels running: {n}"),
**Traffic out** (with "In …"), **Memory** (memory of the agent and the workers,
with "Processes: {n}") and **Disk** (the recording and VOD disk, with the agent
version). The disk turns amber at 85 % and red at 97 %.

| Card | Content |
|---|---|
| **Channels** | The channels running on the server now. Filters **All**, **Running**, **Starting**, **Down** and the search **Search channels**. Columns: **Channel**, **Status**, **Source** (**Primary** or **Backup {n}**), **Uptime**, **Restarts (24 h)**, **First picture** (how long it took when the channel was last started), **Viewers**, **Bitrate**, **Process** (**Agent** or **Worker {pid}**). A click opens the channel. |
| **Processes** | "The agent and the worker processes that read encrypted sources." With **PID**, **Channels**, **Source connections** and **Memory**. |
| **Imports (FFmpeg)** | "Movies and episodes this server is importing." With **File**, **Stage** and **Status** (**Running**, **Waiting**, **Failed**). |

**Restarts (24 h)** counts how often the source dropped in the last 24 hours
and the channel reconnected or switched to a backup. Idle channels are not in
the list; they start when a viewer opens them. An older agent shows nothing
here: "Update it to see its channels and processes here."

---

## 7. How viewers are distributed

For every new viewer the panel picks a stream server like this:

1. **The channel's servers**: the servers ticked in the **Servers** card of the
   channel editor (chapter [Live Streams](./live-streams.md), section 5.7).
   A channel without a ticked server runs nowhere (**No server**, section 3).
2. Of those only the servers that are connected, have reported in the last 15
   seconds, are not draining (section 6.2) and do not send at their **Max
   bandwidth** yet.
3. If servers have **Preferred viewers** (section 6.2), they are asked in this
   order: first those for the viewer's provider, then those for his country, then
   those for everybody, last those that prefer other viewers. The next group gets
   the viewer only when every server of the one before is full. A server that
   takes **Only** other viewers is not asked.
4. Among them the channel's **Viewer distribution** decides, else the one in
   **Settings › Streaming** (section 8):
   - **By free capacity** (default): the more room a server has up to its
     **Max viewers**, the more new viewers it gets; a full server gets none.
   - **In turn**: one server after the other.

The panel counts a line's connections over all servers together. When its limit
is reached, the new viewer is refused; a reconnect from the same device and
address does not count twice.

With **One source server** only one server reads the channel from the provider
(the source server); the others pull it from that server or from the server
they hang under. The source server is the top of the channel's server tree.
When the source server fails, the next one in the tree takes over at once; when an earlier one comes
back, the source moves back to it. When a server cannot reach the server it
pulls from (that one is still connected to the panel, but the way between them
is broken), it reads the provider itself until the panel plans again, as long as
the panel is connected and the provider's connection limit leaves room for it;
its viewers go on.

**When the panel cannot be reached**, a load balancer does nothing on its own:
it lets **nobody new** in, also no line that logs in on it directly. Viewers
already watching go on for the time set under **Viewers without the panel** in
**Settings › Streaming** (default 5 minutes, 0 to 10), so a restart or an
update of the panel does not drop them; then the load balancer ends every
viewer and stops its channels. When the panel is back, it first tells the load
balancers which lines were banned, disabled or changed meanwhile, and their
viewers end at once; connections over a line's limit close after 30 to 90
seconds. While the panel is connected, a banned or disabled line ends at once on
every server. **Cancel server** stops a server at once.

---

## 8. Viewer distribution and play certificate

The settings of the stream servers are under **Settings › Streaming**, in the
cards **Stream servers** (**Viewer distribution**, **Viewers without the
panel**) and **Play certificate**:
chapter [Settings](./settings.md), sections 6.1 and 6.3.

---

## 9. Movies and series on the stream servers

The files imported on the stream servers are in the card **Files on the stream
servers** at the bottom of the **Libraries** page (**Library ›
Libraries**): chapter [Library](./library.md), section 4.6.

The directories a server looks through for new files are in the card **Watch
Folders** on the same page (section 4.7). Which directories the panel may name
there is set on the server itself: `watch_roots` in `/etc/iptvos/agent.json`.
A server whose agent is too old for the card shows **Update this stream
server** there; use **Update agent…** (section 5).

---

## 10. Updates

- **Main**: an update of the panel (chapter
  [Backups & updates](./backups-and-updates.md)) also brings Main's agent to
  the new version. The running agent hands its connections to the new program;
  viewers stay connected.
- **Load balancers** follow by themselves: after the panel's update the panel
  asks each load balancer's agent, one after the other, to update itself to the
  panel's version. The server downloads the signed release itself, checks it,
  and the running agent hands its connections over to the new program: viewers
  stay connected. Nothing is forced. A load balancer keeps its version and shows
  **Update needed** with the reason when:

  | Reason | What to do |
  |---|---|
  | "Its agent cannot update itself yet" | Its agent is older than this function, or was installed before it: one **Update agent…** over SSH sets it up. |
  | "Its agent is older than link protocol 21: it gets no channels and no viewers until it is updated" | A critical error: an agent from before 19 Dec 2026 still checks lines itself while the panel is away, so the panel sends it nothing to serve. **Update agent…** (over SSH). |
  | "Updating it would make its viewers reconnect" | The update needs a restart of the agent (new storage). Use **Update agent…** at a quiet hour. |
  | "It was not connected" | It is updated when it is back. |
  | "The update on the server failed" / "did not answer within 15 minutes" | Read the message on its page, fix the cause, then **Update agent…**. |
  | "The update failed on another server first" | After a failure the rollout waits, so a version that does not work on one server does not reach the next. It goes on by itself once at least as many servers run the new version as failed: fix the failed one, or use **Update agent…** on one server. |
  | "Automatic agent updates are off" | Switch them on in **Maintenance › Updates**, or update by hand. |

  A load balancer that fails never touches the panel or Main. **Maintenance ›
  Updates** says how many servers run the panel's version ("3 of 4 servers are
  on 2.1.0"), lists the others with their state, and has the switch **Update
  load balancers after the panel**. The update's terminal continues with one
  line per load balancer ("==> Load balancer LB Frankfurt: agent updated to
  2.1.0"). Each server's version is in the **Agent** column; the dashboard and
  the server's page show **Update needed** (section 2.2).
- **By hand**: **Server actions › Update agent…** (section 5) updates a load
  balancer's agent over SSH at any time.

#### Repair an older load balancer updater

A load balancer installed before the updater was included in the signed package can show the correct agent version while its updater or legal notices are out of date. If the server was installed over SSH, use **Update agent…** first. Otherwise, use a trusted copy of the IPTV OS source containing the repair command on the load balancer. Run this from the repository root, as an administrator.

```sh
sudo bash panel/internal/streamlink/lbinstall.sh repair
sudo iptvos check
```

Main must keep the signed package for the installed agent version and CPU. The command uses the existing server certificate and checks the signature, package digest and installed agent. A release without LICENSE and NOTICE must be upgraded first. The command keeps a copy of the previous updater in `/opt/iptvos/lib/lbinstall.sh.before-repair`. It leaves the running agent, worker and enrollment in place. Check that LICENSE and NOTICE exist under `/opt/iptvos`.

### 10.1 Operating system updates

These updates only bring the IPTV OS software. The operating system on your
servers (for example Ubuntu or Debian) is yours: the panel installs no
system updates and never restarts a server by itself. The same goes for a
server you rent from IPTV OS. Its page in your customer area has a **Security
updates** card with the same steps.

We recommend turning on automatic security updates and leaving automatic
restart off.

**Ubuntu / Debian**

```bash
apt update && apt install -y unattended-upgrades
dpkg-reconfigure -plow unattended-upgrades
```

This installs security updates once a day. The server does not restart by
itself unless you turn that on: keep `Unattended-Upgrade::Automatic-Reboot` in
`/etc/apt/apt.conf.d/50unattended-upgrades` set to `"false"`. On Debian this
also installs the regular stable updates. For security updates only, keep just
the lines with `label=Debian-Security` in that file.

**AlmaLinux / Rocky Linux**

```bash
dnf install -y dnf-automatic
```

In `/etc/dnf/automatic.conf` set `upgrade_type = security`,
`apply_updates = yes` and `reboot = never`, then turn it on:

```bash
systemctl enable --now dnf-automatic.timer
```

> **Restarts drop live streams.** When a server restarts, or an update
> restarts a service, everyone watching live on it at that moment gets cut
> off. Plan the restart for a quiet hour you pick, and restart the load
> balancers one after another, not all at once.

Is a restart waiting? `ls /var/run/reboot-required` (Ubuntu / Debian) or
`dnf needs-restarting -r` (AlmaLinux / Rocky Linux).

---

## 11. Which network does not arrive

"Customers of one provider say nothing plays since eight. Is it my server, the
name, the certificate, or only their network?" **Monitor › Reach** answers that.

When a viewer starts a channel, the panel sends the player to a stream server,
and the server reports which viewers came. The page counts both by the viewers'
network (its AS number and name, and the country). Counted are lines, not
attempts: a player that tries ten times is one line. Viewers' addresses are not
kept. Servers with an agent from before 2.1.0 are not counted until their
update; the page names them.

### 11.1 Findings now

A network is listed here when many of its lines do not arrive at a server. The
panel checks once a minute. All of this must be true:

- at least 10 lines of the network were sent to the server within ten minutes;
- at least half of them did not arrive, and at least 5 lines. With few lines more
  must be missing, so that chance is no finding: of ten lines, six;
- in the network's own last seven days far fewer were missing. For that the
  network needs a past at this server;
- other networks arrive at the server meanwhile, at least 10 lines of them. The
  panel waits until it has seen that several times, minutes apart.

In the evening that takes five to ten minutes, in a small network longer.
Several networks that stop at once, such as all of one country, are each a
finding.

So none of these is a finding: a server that is down or being updated (nobody
arrives there), a night with three viewers, playlist downloads, apps that only
try an address and leave. **Smaller networks are never judged**: their customers
can still have a problem that this page does not show.

Each finding says since when, how many lines, whether the same network still
arrives at your other servers, and one of these states:

| State | Meaning |
|---|---|
| **Does not arrive** | At most one in ten lines arrives. |
| **Arrives worse** | Some arrive, clearly fewer than usual. |

Below it stands where the trouble is. The panel and up to ten of your other
stream servers look at the server's play addresses: the name (IPv4 and IPv6),
the port, the certificate and the answer.

| Text | What to do |
|---|---|
| **The server is down: no place gets a connection to …** | Look at the server and its firewall (sections 2.2 and 6). It is said only when none of its addresses takes a connection. |
| **No place gets a connection to …; another address of the server takes connections.** | The server works. Look at this one address: its port in the firewall, its proxy, its DNS record. |
| **The name does not resolve: …** | Check the DNS record of the play domain. |
| **The name leads to an address the panel does not know as this server's: …** | Check the DNS record, or add the address to the server. |
| **The certificate has expired: …**, **… is for another name: …**, **… is not trusted: …** | Renew it (section 2.3). |
| **… is fine from 2 of 3 places and not from the others.** | Something between some networks and the server. Ask the server's provider. |
| **Everything is fine from 3 other places; … does not arrive.** | Server, name and certificate work. The trouble is between this network and the server. |

Looked at are the addresses viewers are sent to now. One whose own check failed
(such as **Port not reachable** in the server's list) is listed as "Not looked at". To an address inside a network (such as
`10.…` or `192.168.…`) a connection is made only when the panel knows it as the
server's own.

The page says that viewers do not arrive, never why. It changes nothing: nobody
is moved to another server because of a finding.

- **Show lines** opens **Lines** with only the lines concerned (with the right
  to see lines).
- **History** draws the arrivals of this network at this server.
- **Check addresses** has the addresses looked at again now.
- **Write a note** tells the customers of this network on the status page (chapter
  [Status page and maintenance](./status-page.md), section 3.3).

A finding ends when the network arrives again for five minutes, or when nobody
of it was sent there for an hour. While the server itself is away, it waits up
to a day for it. It is then under **Earlier findings** for 30
days.

You are told by the alert threshold **A network does not arrive** (**Streams ›
Events › Alert thresholds**), which is on from the start: one message per finding, such as "Network Example Telecom
(ES) has not reached LB Frankfurt since 20:05 (41 lines).", and one when it is
over.

### 11.2 Servers and networks

**Servers** compares the last hour of each server with its last seven days, all
networks together. **Networks** lists every network at every server: lines sent,
share that arrived, the usual share and the time until the viewer was there. Each
line counts once per quarter of an hour. Filter by network or AS number, server,
country and time. Networks with fewer than three lines in a quarter of an hour
are together in **Other networks**. The numbers are kept for 30 days,
but at most 3 million rows, one per network, server and quarter of an hour: 15
servers with 200 networks each fill that in about ten days, and the oldest go
first.

The limits are under **Settings › Streaming › Reach watch** (chapter
[Settings](./settings.md), section 6.7).

---

## 12. Who may do what?

| | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| View the **Servers** page | yes | yes | with the **Servers** right (read) | yes, without the addresses |
| Open a server's page | yes | yes | with the **Servers** right (read) | no |
| **Add load balancer**, **Server actions**, a server's **Settings** tab | yes | yes | with the **Servers** right (write) | no |
| View **Reach** | yes | yes | with the **Servers** right (read) | yes, without the addresses |
| **Check addresses**, notes on the status page | yes | yes | with the **Servers** right (write) | no |
| **Watch Folders** of a server (on the **Libraries** page) | yes | yes | with the **Movies & series** right | no |

---

## 13. Frequently asked questions

**Do I need load balancers at all?**
No. Main delivers by itself. Load balancers pay off when the bandwidth or CPU
of the panel's server is no longer enough, or when you want to serve viewers in
other countries from closer by.

**Main shows "Waiting for its agent".**
The agent signs up by itself within a minute. If it stays, run
`sudo iptvos check` on the panel's server and take the next step it prints
(section 3).

**The install says the agent did not connect.**
The load balancer must reach the panel's port 8444. Check the firewall of the
panel's server and your provider's.

**I reinstalled the load balancer and now the panel reports a changed SSH
key.**
The panel only goes on with the key it saved the first time, and nothing
replaces a saved key. Remove the server with **Remove…** and add it again with
the new fingerprint from the server's console.

**How do I take a load balancer out of service?**
For a while (maintenance): turn on **Drain: stop new viewers** on its page
(section 6.2) and wait until **Viewers** is 0. For good: **Remove…**. Its
viewers and channels stop at once. New viewers go to the other servers. To use
it later, add it again.

**The play certificate stays on "Waiting for a server".**
The panel only asks when at least one stream server is connected. Check that
the servers show **Connected**.

**The certificate fails.**
The error is shown on the card. Usually a name does not point to the servers
yet, or port 80 of a server is closed (chapter [Settings](./settings.md),
section 6.3).
