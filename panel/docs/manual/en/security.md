---
description: "Protect your IPTV OS panel against bots, guessed passwords, shared accounts, VPNs and attacks on the main server, and set up access codes."
---

# Security

Under **Settings**, in the **Security** group of the menu, you protect your panel and your streams: against
bots on the sign-in forms, against guessed line passwords, against shared
accounts, against VPNs and data centres, against attacks on the main server and
against clients you don't want at all. On top of that come the **Access codes**,
the secret addresses of your panels.

The running example: your panel runs at `panel.example.com`. A scraper in a data
centre keeps fetching playlists, and one line is obviously used in several
countries at once. You set up the protection so that both stop, and you put the
panel behind Cloudflare.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **ALTCHA** | A small computing puzzle the browser solves before a form is sent. It costs bots time; people notice nothing. |
| **Brute-force protection** | Blocks an IP for a while after too many wrong line passwords. |
| **Account sharing** | A line is used from more IPs or countries within 24 hours than you allow. |
| **VPN block** | Refuses lines that come through a VPN, a proxy or a data centre. |
| **ASN** | The number of a network, e.g. a hoster's. With it you block a whole provider at once. |
| **Origin protection** | Hiding the main server's address and binding playlist links to the viewer. |
| **Playlist link** | A stream link in an M3U playlist. If you want, it opens only at the viewer's connection and only for a set time. |
| **Access code** | The secret first part of a panel's address, e.g. `/k7m2q/login`. |

The short version:

> **Keep ALTCHA and the brute-force protection on, keep the admin code secret,
> put the panel behind Cloudflare and run the leak check afterwards.**

---

## 2. How the page is laid out

The security settings are the **Security** group in the menu on the left of
**Settings** (on small screens: tabs above the page). Each section has its own
address that you can bookmark:

| Section | Address | Contents |
|---|---|---|
| **Protection** | `/settings#protection` | ALTCHA, brute-force protection, sign-out after inactivity, account sharing, VPN block |
| **Origin protection** | `/settings#origin` | Cloudflare, playlist links, leak check |
| **Countries** | `/settings#countries` | one country rule for all lines |
| **Blocked IPs** | `/settings#blocked-ips` | IPs and CIDR networks that are refused |
| **Blocked networks** | `/settings#blocked-networks` | whole networks by their AS number |
| **Never block** | `/settings#never-block` | exceptions that are never blocked |
| **User agents** | `/settings#user-agents` | clients recognised by their user agent |
| **Temporary bans** | `/settings#bans` | IPs the brute-force protection is blocking right now |
| **Networks** | `/settings#networks` | the networks your lines came from |

Next to each list is the number of entries in force. The old address
`/settings#security` opens **Protection**. "Search settings…" at the top of the
page also finds the security settings (chapter [Settings](./settings.md),
section 2.1).

You save **Protection** and **Origin protection** with the bar at the bottom of
the page ("Save {n} changes"), like the rest of the settings. The lists, the
proxycheck.io key and the access codes save at once: "Changes to the lists apply
right away."

---

## 3. Protection

### 3.1 Bot protection on public forms (ALTCHA)

"Sign-in, registration and password reset – panels, customer area and
checkout."

- **Require ALTCHA** (on by default). "Off: the forms work without the check (e.g.
  for scripts during tests)."
- Protected are sign-in, registration, "forgot password" and the reset on the
  admin and reseller panels and in the customer area, plus the contact form of
  the storefronts.
- Addresses that request a great many puzzles or send wrong solutions get much
  harder puzzles for 10 minutes. Each solution counts only once.

Below, **Last 14 days** shows what ALTCHA did:

| Tile | Meaning |
|---|---|
| **Let through** | Forms sent with a valid solution |
| **Refused** | Forms without a solution or with a wrong one – typically scripts |
| **Reused solutions** | A solution was sent a second time and blocked. |
| **Harder puzzles** | How often addresses that behave like a bot got harder puzzles. |

The panel's recommendation: "Keep it on."

### 3.2 Brute-force protection

It blocks an IP for a while after too many wrong line passwords.

| Field | Default | Meaning |
|---|---|---|
| **Failed logins before blocking** | 10 per IP / 15 min | 0 = off |
| **Block duration** | 60 minutes | up to 10,080 minutes (7 days) |

Wrong passwords count wherever a line signs in: playlist, player API, stream
links, EPG and VOD, MAG boxes, the app and the customer area (including customer
logins by e-mail). When the limit is reached:

- The IP goes onto **Temporary bans** (section 5.5) and gets no answer until the
  block duration is over.
- The username is also locked for 5 minutes, from other addresses too.
- You get a notification of the **Security** type (chapter
  [Settings](./settings.md), Notifications).

For MAG boxes the panel also blocks an IP that sends 6 sign-ins of unknown boxes
within one hour.

The brute-force protection never blocks IPs and networks on **Never block**.

> **Note:** signing in to the admin and reseller panels does not count here. It
> has its own fixed limit (more than 10 wrong passwords for an account or 30
> attempts from one IP within 15 minutes, chapter
> [Getting started](./getting-started.md)). That does not block the IP; it is
> only turned away for a short while.

### 3.3 Sign-out after inactivity

Also on this card:

| Field | Default | Applies to |
|---|---|---|
| **Sign out panels after inactivity** | 20 minutes | team and resellers |
| **Sign out the customer area after inactivity** | 20 minutes | customers in the customer area |

A countdown shows the time left, and a warning comes one minute before; 0 = off.
The limit is enforced on the server, not just in the browser: what counts as
activity is what you do in the panel, not an open tab.

### 3.4 Account sharing

"A line used from more IPs or countries within 24 hours than allowed is reported
(Notifications › Security) and marked in the line list."

| Field | Default | Meaning |
|---|---|---|
| **Max. IPs per line** | 10 in 24 h | 0 = off |
| **Max. countries per line** | 2 in 24 h | 0 = off |
| **When exceeded** | **Only report** | **Only report** ("You decide what happens.") or **Disable the line** |

With **Disable the line** the panel disables the line right away and its streams
stop. It stays disabled until you switch it back on. The panel's advice: "Mobile
users change IPs often – keep the IP limit generous."

There is at most one notification per line every 6 hours. Restream lines are
never checked here; for them there is the restream suspect list (chapter
[Incidents & restream](./incidents-and-restream.md)).

### 3.5 VPN, proxy and data centre block

"Restreamers and account sharers often use servers or VPNs; players at home or
on mobile don't." This block protects your panel from your customers' own VPNs.

| Field | Default | Meaning |
|---|---|---|
| **Block VPNs, proxies and data centres** | off | "For streams, playlists and the player API. Single lines can be exempted (line → Allow VPN)." |
| **Detection** | built-in | see below |
| **Always block (ASN)** | empty | Networks that always count as VPN, one per line, e.g. `AS64500` |

The two kinds of **Detection**:

- **Built-in (network list, no external service)**: "Checks the network of the IP
  against known hosting and VPN providers. Fast and private; misses some VPNs." It
  is based on the DB-IP ASN Lite network database, which the panel downloads on
  start.
- **proxycheck.io**: "Asks proxycheck.io per IP (cached for a day; up to 1,000
  lookups a day without a key). Falls back to the built-in check." A
  **proxycheck.io API key** gives more lookups. **Save** stores the key at once
  and encrypted, **Remove** deletes it.

Under **Check an IP** you enter an address and click **Check**. The panel shows
the network and whether it treats the IP as **VPN / data centre** or **Home /
mobile**, with the reason, e.g. "known hosting network" or "on your block list".

Exceptions:

- You exempt single lines with **Allow VPN** on the line (chapter
  [Lines](./lines.md), **Restrict access**). Only the team can do this.
- IPs, networks and ASNs on **Never block** never count as VPN.

> **Caution:** **Always block (ASN)** only works while **Block VPNs, proxies and
> data centres** is on, and not for lines with **Allow VPN**. To block a network
> for everyone and always, add it to **Blocked networks** (section 5.2).

---

## 4. Origin protection

"Whoever knows the main server's address can attack it – then panel, shop,
logins and streams stop. Put the panel behind Cloudflare, let only Cloudflare and
your load balancers through the firewall, and bind stream links to the viewer.
Streams keep running directly from the load balancers (no double bandwidth).
None of this is required: the panel works fully without Cloudflare."

Each card has a "What is this?" tip with what it does, what it brings and what
is recommended.

### 4.1 Cloudflare in front of the panel

The main server can run behind Cloudflare's proxy, but it does not have to.
Without Cloudflare everything works as it is; nothing on this page needs to be
switched on. Stream servers never run behind Cloudflare: their records stay
"DNS only".

**How the panel learns the visitor's address.** Cloudflare reports it in a
header (CF-Connecting-IP). The header counts only when the request comes from
one of Cloudflare's networks, over IPv4 or IPv6:

- With the **Cloudflare mode** on, it counts for every request from those
  networks.
- With the mode off, it counts only for a request to one of the panel's own
  names that the panel itself found "Proxied". The panel looks its names up in
  the background every two minutes and after each change to a domain.
- A header that names a private, local or Cloudflare address never counts.

In every other case the address is the one that connected. For a request from
Cloudflare's networks that names no visitor, that is an address of Cloudflare's,
which many people share: the panel writes no ban for such an address. It holds
those requests back instead, to 30 a minute per address, and for 15 minutes
after wrong sign-ins reached the limit.

Cloudflare's networks carry the traffic of all its customers, not only yours.
What makes it certain that only your zone reaches the server is outside the
panel: the server's firewall, with ports 80 and 443 open for Cloudflare's
networks only, together with **Authenticated Origin Pulls** at Cloudflare
(SSL/TLS › Origin Server), where the server accepts only connections that show
your zone's certificate. Set both up before you rely on the addresses.

A badge on the card shows whether you are reaching the page through Cloudflare
or directly.

- **Cloudflare mode** (off by default): "Main runs behind Cloudflare: the panel
  takes the visitor's address from Cloudflare for every request from its
  networks and renews the list of networks daily. Off: only for your own names
  that the panel found proxied." With the mode off the panel uses its built-in
  list and makes no request to Cloudflare.
- Below it the card shows which address the panel sees for you and how many
  Cloudflare networks it knows.

**The panel notices it by itself.** Two notices appear on this page and among
the health notices on the dashboard. They count the requests of the last two
hours; requests from Cloudflare's networks that ask for another name than one
of your proxied ones count for neither:

| Notice | What it means | What to do |
|---|---|---|
| **Visitors come through Cloudflare, but the Cloudflare mode is off** | A name of the panel is "Proxied", or at least 100 requests came through Cloudflare to such a name. | **Switch on Cloudflare mode** in the notice. |
| **The Cloudflare mode is on, but nobody comes through Cloudflare** | No name of the panel is "Proxied"; at least 300 requests came straight to the server and none through Cloudflare. | Set the record to "Proxied" at Cloudflare, or **Switch off Cloudflare mode**. |

Both buttons open a dialog that says what changes before anything is saved.
Switching the mode takes no address for viewers away: a name of Main that does
not run through Cloudflare keeps serving them. Main's own address is its address
for viewers only while that name is not "Proxied"; when it is, give Main a play
address that is "DNS only" (**Servers**, Main, **Addresses**) or give the
channels stream servers.

**Main behind Cloudflare, step by step.** The card lists seven steps. Each shows
by itself whether it is **Done**, **Open**, **Optional** or has a **Fault**:

| Step | Done when |
|---|---|
| **Domain at Cloudflare** | A name of the panel uses Cloudflare's name servers. |
| **Records** | A name of Main is "Proxied" and no stream server's name is. |
| **SSL/TLS mode** | The Cloudflare check found the encryption in order. Set "Full (strict)" when the server has a valid certificate for the name, otherwise "Full"; never "Flexible". |
| **API token** | A token is connected under **Settings › Domains**. Optional. |
| **Cloudflare mode** | The mode is on. |
| **Cloudflare check** | The last check of all domains found no serious fault. |
| **Leak check** | The leak check (4.3) ran and found nothing to warn about. |

#### Cloudflare check

**Check Cloudflare** asks every domain of the panel through Cloudflare the way
browsers, apps and boxes do, and reads the zone's settings when the API token may.
It changes nothing. The names are asked side by side; the whole check takes less
than a minute, and a name that was not done in that time says so. The same check
for one domain is under **Settings › Domains**, **Actions**, **Check Cloudflare**.
The full check is for the names the panel answers on. For a stream server's name
and for a name that is switched off, the entry reads **Check: proxied by
Cloudflare?** and tells only that. For each fault the check says what is wrong,
what it does to customers (**For customers**) and the place at Cloudflare to
change it (**Where to change it**):

| Fault | For customers | Where at Cloudflare |
|---|---|---|
| SSL/TLS mode Flexible (or Off) | Redirect loop in the browser, sign-ins refused | SSL/TLS › Overview › Configure: Full (strict), or Full without a valid certificate on the server |
| No valid certificate from this server (error 525, 526) | Cloudflare's error page over HTTPS | Record "DNS only" until **Domains** shows the certificate, then "Proxied" again |
| Cloudflare has no certificate for the name | Connection refused over HTTPS | SSL/TLS › Edge Certificates |
| Cloudflare does not reach this server (error 520 to 530) | Panel, shop and player API down | The record and the server's firewall, ports 80 and 443 |
| Always Use HTTPS | Old set-top boxes and many apps stop | SSL/TLS › Edge Certificates › Always Use HTTPS: off |
| Plain HTTP does not answer | Boxes and apps set up with http:// cannot connect | Port 80 at the firewall, rules at Cloudflare |
| The certificate check is redirected or challenged | This server's certificate may not renew | Security › Security rules, Rules › Redirect Rules |
| A visitor check or block in front of player API, playlist, guide or portal | Apps and boxes get no playlist, no guide, no sign-in | Security › Settings › Bot traffic: Bot Fight Mode off; Security › Security rules |
| Answers from Cloudflare's cache | Old playlists, expired links, another customer's answer | Caching › Cache Rules |
| Cloudflare rewrites the pages (Rocket Loader) | Panel, customer area or shop stay blank | Speed › Settings › Content Optimization |
| Cloudflare does not pass on the visitor's address | Bans and limits hit the wrong people | Rules › Settings › Managed Transforms |
| Under Attack Mode | Apps and boxes cannot pass the check page | The zone's Overview › Quick Actions |
| A stream server's name runs through the proxy | Cloudflare's terms do not allow video through its proxy; it may limit the zone | DNS › Records: "DNS only" |
| Main serves channels under a proxied name | The same | Stream servers for the channels, or a play address that is "DNS only" |

The panel proves the cache fault with two requests for the same address and
Cloudflare's own answer headers. Its own answers carry `no-store` wherever they
hold a line's data or a sign-in, so Cloudflare's default settings cache none of
them.

**Fix it…** appears where the API token may change the setting (encryption
mode, Always Use HTTPS, Rocket Loader, Under Attack Mode, Bot Fight Mode), and
only for a name the panel answers on. A setting at Cloudflare belongs to the
whole zone. The dialog **Change a setting of the zone … at Cloudflare?** names
the zone, the old and the new value and what the change means for the other
names in that zone; only after **Change it** the panel changes that one setting
and writes it to the audit log. It never changes anything by itself. Only the
owner can do this. Without the permission the check names it, and you change the
setting by hand; the permissions are in chapter [Settings](./settings.md),
section 5.2.

For the encryption mode the panel first makes a TLS handshake with this server
on port 443 for the name and shows the result under **This server's
certificate**:

| This server answers with | The panel offers |
|---|---|
| a valid certificate for the name | Full (strict) |
| a certificate a strict check would refuse (self-signed, another name, out of date) | Full |
| no HTTPS for the name | nothing: let the server get its certificate first |

A Cloudflare Origin certificate counts as the second case: the panel cannot
tell it from a self-signed one. Set "Full (strict)" by hand then.

Two limits of Cloudflare the check cannot test:

- **Time.** Cloudflare ends a request whose answer has not begun after 125
  seconds (error 524). The panel answers long jobs in the background. A guide
  file that is not ready after 90 seconds answers a player behind Cloudflare
  with "try again in a minute" instead of letting it run into that error; the
  file goes on being built for the next request.
- **Uploads.** Cloudflare passes on uploads up to the zone's limit: 100 MB on
  the Free and Pro plans, 200 MB on Business, more on Enterprise. When you open
  the panel through Cloudflare and pick a larger file (guide file, playlist,
  recording for the fingerprint, backup for an import, film), the dialog **This
  file is larger than Cloudflare passes on** names the limit, which is your
  zone's own when the API token may read the zone's settings. **Send anyway**
  sends the file; to be sure, open the panel on an address that does not run
  through Cloudflare, or give the file as a URL where the page offers that.

> **Caution:** never route the play domain of the stream servers, which carries
> the video, through Cloudflare (chapter [Settings](./settings.md), section 6.3).

The panel does not set up the main server's firewall for you. Letting only
Cloudflare and your load balancers through is something you configure at your
hoster or on the server itself.

### 4.2 Playlist links bound to the viewer

"The stream links of an M3U playlist open only from the address that loaded it,
and only for the lifetime below."

| Field | Default | Meaning |
|---|---|---|
| **Bind playlist links to the viewer's address** | off | The stream links of a playlist open only at the connection that loaded it. A playlist that was passed on does not play elsewhere. |
| **Playlist link lifetime** | 24 hours | How many hours the links can be opened, 1 to 720. A stream that is playing goes on. |

The update from 2.0.3 or older switches both off once, also when a value was
stored: these options had no effect before. **Encrypted, expiring** under
**Playlist & API** goes back to the encrypted links as well. Switch on again what
you want.

Good to know before you switch it on:

- It applies to M3U playlists loaded **from now on**. Playlists your customers
  already have keep working until their app loads them again.
- With IPv6, the whole home network (/64) counts as one address. A device with
  IPv4 and IPv6 plays over both.
- Behind Cloudflare the link is bound to the visitor Cloudflare names (4.1), and
  it stays bound with the **Cloudflare mode** on. Only a request from
  Cloudflare's networks that names no visitor while the mode is off is not
  bound; then only the lifetime counts.
- Behind another proxy or CDN that is not Cloudflare, leave it off: the panel sees
  the proxy's address there, and when that changes, customers are refused.
- When a customer changes the connection, for example from home to mobile, the
  app has to load the playlist again. Until then the links are refused with the
  message to load the playlist again.
- Choose a lifetime longer than the time your customers' apps take to reload the
  playlist, often 24 hours.
- Apps that fetch the playlist through a server of their own cannot play it.
- Films and episodes from a remote source that the panel passes on itself get a
  link of the same kind, also in apps that sign in. A film that is playing can go
  on being watched and seeked for twelve hours after the lifetime.
- When you shorten the lifetime, playlists older than the new one have to be loaded
  again at once. What a customer opened in the last twelve hours goes on.
- Otherwise not covered are apps that sign in with the user name (Xtream Codes API) and
  the channels in the lists of receivers (**More devices**, Enigma2 bouquets): a
  receiver loads its list once, so their links stay. Movies and series in such a
  list are covered.
- With **Legacy (username/password in the link)** under **Playlist & API** the
  option has no effect; the page then says so.

Switching it off again frees the links that are already out at once.

### 4.3 Leak check

"Looks for places that reveal the main server's address: domains not running
through Cloudflare, reseller DNS, the public URLs and channels the main server
streams itself." **Run check** runs it; "Run it after every change to domains,
Cloudflare or load balancers."

Possible results and what to do:

| Message (shortened) | What to do |
|---|---|
| The main server's public address is unknown | Enter the main server IP under **Settings › Domains**, Cloudflare DNS. |
| {host} points straight to the main server | Switch the record to "Proxied" in Cloudflare. |
| {host} has no DNS record | Create the record or remove the domain. |
| {host} points to another address | Check whether the address is right. If it is an address of the main server the panel does not know, enter it under **Main server IP**. |
| Live channels have the main server in their server list | Give these channels only load balancers (channel, section **Servers**). |
| Domains run through Cloudflare but the Cloudflare mode is off | Turn on the **Cloudflare mode**: the list of Cloudflare's networks is then renewed daily. |
| Playlist links are not bound to the viewer's address | If playlists are passed on: turn on **Bind playlist links to the viewer's address**. |

The check looks at your domains, the resellers' DNS, the public URL and the
channels' servers. It does not see everything: mails you send yourself or old DNS
entries, for example, are not checked.

---

## 5. Lists

Here you block addresses, networks and clients by hand. The lists apply to
everything lines and customers use: player API, playlists, streams, EPG, VOD,
MAG portal, app, customer area and shop. They do not block the admin and reseller
panels.

### 5.1 Blocked IPs

"Single IPs or CIDR networks; their requests are refused." Your own IP is shown
at the top. The panel refuses an entry that would block your own IP.

### 5.2 Blocked networks

"Whole providers by their AS number (e.g. a hoster): every request from their
addresses is refused." Enter the AS number with or without "AS". Here the panel
does not check whether your own IP is inside the network.

### 5.3 Never block

"IPs, networks and ASNs listed here are never blocked – not by the lists, bans,
the brute-force protection, the VPN block or the country rule." When adding, you choose the type:
IP / network or ASN. This is the place for, say, your office, your own servers
or a partner who uses many lines from one address.

### 5.4 User agents

"Clients whose user agent contains an entry, or is an entry of the type Exact as
a whole, are refused (not case-sensitive); &lt;empty&gt; blocks clients without one."

When adding, you choose the **Type**:

- **Contains**: the entry is a part of the user agent. `curl/` refuses every
  client whose user agent has `curl/` somewhere in it.
- **Exact**: the entry is the whole user agent, as the client sends it. Use it
  when a part would also catch players you want to keep.

Each entry shows its type next to it. Entries from before this choice existed are
**Contains** and work as before.

Above the list is the switch **Refuse clients without a user agent**: "Apps and
players send one; scripts often do not. Addresses on the Never block list are not
refused." It is off at first. The entry `<empty>` does the same and keeps working.

**Add recommended list** adds typical scripting tools, e.g. `curl/`, `wget`,
`python-requests` and `<empty>`. Check first whether any of your customers uses a
player that identifies itself like that.

### 5.5 Temporary bans

The **Blocked IPs** card shows whom the brute-force protection is blocking right
now: "Temporarily blocked after too many failed logins. They are released
automatically." The columns are IP address, reason (e.g. "Too many failed
logins") and expiry.

- **Unblock** releases an IP at once and resets its failure counter.
- **Flush list** lifts all temporary bans.

You don't add anything here by hand. Notifications about bans link straight to
this section.

### 5.6 Adding, changing, removing entries

In the lists 5.1 to 5.4:

1. **Add** opens "Add to: {name}".
2. Under **Entries**, one value per line (commas work too, except for user
   agents). Lines starting with `#` are ignored.
3. Optionally a note, e.g. "scraper, abuse report".
4. **Expires**: never, or after one hour up to 90 days. "After that the entry
   stops working (it stays listed as expired)."

The table shows the entry, the note, who added it and when, and when it expires.
From the row menu: **Edit** (note and expiry only; **Unchanged** keeps
the expiry, any other choice counts from now) or **Delete**. Select several rows to remove them at once; **Flush list**
removes everything.

New entries take effect on all servers within about 30 seconds. Expired ones stay
in the list marked **Expired** until you delete them; adding such an entry again
puts it back into force.

### 5.7 Countries

"Where viewers may watch from, for every line. A line's own allowed countries
and the Never block list win. Viewers whose country is unknown pass."

Under **Rule** you choose:

| Rule | Effect |
|---|---|
| **Off** | No country rule for the panel. |
| **Allow only these** | Viewers from any other country are refused. |
| **Block these** | Viewers from these countries are refused. |

Under **Countries** you pick the countries. A rule without countries refuses
nobody. The rule holds for everything a line uses: player API, playlists, EPG,
live streams, movies, series, catch-up and the portal. A refused viewer sees the
"blocked" status video; the refusal has the reason "country not allowed".

Three things come before the rule:

- A line with **Allowed countries** of its own (chapter [Lines](./lines.md))
  follows only its own list.
- IPs, networks and ASNs on **Never block** always pass.
- A viewer whose country the panel cannot tell passes, and so does everybody
  while the country database is not loaded.

Before you save, the panel counts from the line IP history: "{refused} of
{active} lines used in the last 7 days would have been refused." A line counts
when one of its addresses would have been refused. Then press **Save**. Viewers who are
watching at that moment keep their running connection; the rule applies from
their next request.

### 5.8 Networks your lines came from

"The networks the most lines were used from in the last 30 days, from the line
IP history." The table has the columns **Network** (name and AS number),
**Lines** and **Refusals** (refused requests from this network in the same time).
**Hosting** marks a data centre or hosting network by the panel's list; viewers
at home rarely come from one. The table is worked out anew every five minutes.

The menu at the end of a row has **Block** (adds the network to **Blocked
networks**) and **Never block**. A network that is on one of the lists shows
**Blocked** or **Never blocked**.

The network of an address is known from the moment the network database is
loaded. Addresses of the last 30 days that were recorded before get their network in
the background.

### 5.9 Refusals

**Monitor › Refusals** shows the requests the panel refused, over all lines: "a
count per hour, reason, line and address". One row stands for all refused
requests of one line from one address with one reason within an hour, so a flood
of requests is one row with a high number under **Attempts**.

- The tiles at the top count by reason; a click filters the table.
- Filters: the search field ("Address, AS number or user name"), the reason and
  the time (**This hour**, **Last 24 hours**, **Last 7 days**, **Last 30 days**).
  Counts are per clock hour: a time covers the running hour and the full hours
  before it. Up to 24 hours the page follows by itself; longer times are read
  when you choose them.
- **Top addresses** and **Top networks** list where the most refused requests
  came from in the chosen time.
- The menu of a row has **Block IP**, **Never block** and **Open line**.
- An IPv6 address is counted as its /64 network (one connection at home), and
  **Block IP** then blocks that network.
- Team members without access to **Lines** see a line's number instead of its
  user name and cannot search by user name.

Counted is what the panel itself refuses where viewers come in (player API,
playlists, guide, portal, customer area, streams and encrypted links):

- a blocked address, network or user agent, and too many requests;
- a wrong password, an unknown user name and a user name that is locked after
  too many wrong passwords;
- a line that is expired, disabled or refused by its own rules or the country
  rule;
- a set-top box that is not accepted;
- more playlists or guides in an hour than allowed;
- a link that does not open.

User names that match no line, links and passwords are never kept.

Not counted: what a stream server refuses on its own (a viewer link that was used
twice, ran out or came from another address) and sign-ins to the admin and
reseller panel.

Refusals are kept for 30 days (**Settings › Data & logs**, row **Refusals**). An
hour holds at most 10,000 different rows; further ones are counted by their
reason only. Resellers do not see this page.

### Example: stopping the scraper and the shared line

1. The account sharing notification shows you the line. Under **Protection ›
   Account sharing** you leave **Max. countries per line** at 2, set **When
   exceeded** to **Disable the line** and keep **Max. IPs per line** generous at
   10. Then save with the bar at the bottom.
2. The scraper comes from a data centre. Under **Check an IP** you enter its
   address: **VPN / data centre**, with the hoster's AS number.
3. Under **Lists › Blocked networks**, **Add**, enter the AS number, note
   "scraper", **Expires** 30 days.
4. Your own monitoring runs at the same hoster: add its IP under **Never block**.

---

## 6. Access codes

The access codes are not in the Security group but under **Settings › General** on
the **Access codes** card. "The panels live under their own secret address. Team
accounts sign in only on the admin panel, resellers only on the reseller panel."

| Field | Meaning |
|---|---|
| **Admin panel** | "Keep it secret, like a second password." The dice next to it generates a random code. |
| **Reseller panel** | "Your resellers use this address; it may be known." |

Below, the **Admin panel address** and the **Reseller panel address** are ready to
copy. Rules: "3–40 characters: lowercase letters, digits, - and _; both codes
different; not a reserved word (api, account, shop …)."

When you save, the panel asks "Change the access codes?": "The old addresses stop
working at once; tell your team and resellers." Your browser then moves to the
new address.

- Only the owner can change the codes.
- If the admin panel still uses the address `/admin`, the panel warns: "Choose
  your own code so bots cannot find the sign-in."
- Signing in on the wrong panel gives the same message as a wrong password.
- Forgot the address? Run `iptvos access-path rotate` on the server: it makes a new
  address for the admin panel and shows it once. The old one stops working.

---

## 7. Recommended basic settings

This list is based on the recommendations the panel gives itself:

- [ ] Keep **Require ALTCHA** on.
- [ ] Under **Access codes**, choose your own code for the **Admin panel** and
      keep it secret.
- [ ] Route panel, login and shop domains through Cloudflare (the free plan is
      enough), then turn on the **Cloudflare mode** and run **Check Cloudflare**.
- [ ] If playlists are passed on, turn on **Bind playlist links to the viewer's
      address** (section 4.2).
- [ ] Run the **Leak check** after every change to domains, Cloudflare or load
      balancers.
- [ ] With **Disable the line** for **Account sharing**, keep the IP limit
      generous.
- [ ] Optionally use **Add recommended list** under **User agents**.

---

## 8. Who may do what?

| Action | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| View security | ✓ | ✓ | area **Settings** | ✓ (without ALTCHA numbers, **Check an IP** and **Leak check**) |
| Change protection and origin protection | ✓ | ✓ | area **Settings**, write | – |
| Edit lists and bans | ✓ | ✓ | area **Settings**, write | – |
| **Check an IP**, **Leak check** | ✓ | ✓ | area **Settings** | – |
| Change access codes | ✓ | – | – | – |
| **Allow VPN** on a line | ✓ | ✓ | area **Lines & packages**, write | – |

Resellers do not see the settings.

---

## 9. Frequently asked questions

**A customer says they suddenly can't get in.**
Look under **Temporary bans** to see whether their IP is blocked and click
**Unblock**. If their player still has old details after a password change, they
will be blocked again; then they have to correct the login in the player.

**I blocked myself.**
The lists don't block the admin panel, so you can still get in. Delete the entry
or add your IP under **Never block**.

**Since Cloudflare, lots of customers get blocked at once.**
Run **Check Cloudflare** under **Origin protection**. Either Cloudflare does not
pass on the visitor's address, or the request came through a network of
Cloudflare's the panel does not know yet: turn on the **Cloudflare mode**, which
renews the list every day. With the mode off, customers who use a name the panel
does not know as one of its own "Proxied" names all count as Cloudflare's
address and are held back together: add the name under **Settings › Domains**
or switch the mode on.

**A customer uses a VPN on purpose. How do I let them through?**
Turn on **Allow VPN** on their line (chapter [Lines](./lines.md)).

**Can someone copy my whole library with one line?**
The panel makes it slower and easier to see, it does not prevent it. **Settings ›
Streaming › Delivery speed of movies and episodes** (off until you turn it on)
sends the files of your own library at a multiple of their bitrate instead of as
fast as the network allows; titles passed on from a provider are not slowed
(chapter [Library](./library.md), section 4.2). And a line that fetches many
titles nearly whole in far less time than they take to watch is listed under
**Restream suspects** with the reason **Copies the library**, as a hint; the
chapter [Incidents & restream](./incidents-and-restream.md), section 3.1, says
what this finds and what not. Nothing is blocked by itself.

**A playlist that was passed on still works.**
Check that **Bind playlist links to the viewer's address** is on. It applies to
playlists loaded after that. Apps that sign in with the user name are limited by
the line's connections and by **Account sharing**.

**Why can I see the access codes but not change them?**
Only the owner can change them.
