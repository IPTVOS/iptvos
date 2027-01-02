---
description: "IPTV OS settings: panel name and language, domains, streaming output, playlist links, e-mail, alerts, MAG sign-in and how long logs are kept."
---

# Settings

Under **Settings** you decide how your panel works as a whole: name and
language, domains, how streams are delivered, which links playlists contain, how
e-mail is sent, where alerts go, how MAG boxes sign in and how long logs are
kept. The **Security** sections have a chapter of their own: [Security](./security.md).

The running example: your panel is called "Muster TV" and runs at
`panel.example.com`. Your customers should enter `tv.example.com` in their apps,
streams go out through `live.example.com` on a load balancer, and server problems
should reach your phone on Telegram.

The menu entry is in the **Settings** section. "The panel's settings by
topic."

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Panel domain** | The address the admin and reseller panels answer on. |
| **Login DNS** | The address your customers enter in their apps. |
| **Notification channel** | A target for alerts: a Telegram chat, an e-mail address or a webhook. |
| **Retention** | How many days a log or history is kept before the panel deletes it. |

The short version:

> **Change it, then click "Save {n} changes" at the bottom. Cards with their own
> button save at once.**

---

## 2. The menu, the search and saving

The page has one menu on the left, in groups. On small screens the same entries
appear as tabs above the page.

| Group | Section | Contents | In this chapter |
|---|---|---|---|
| **Panel** | **General** | Server, access codes, lines and resellers, catalogue | 3 |
| | **Domains** | Domains, Cloudflare DNS | 5 |
| | **Reseller groups** | The groups and their permissions, chapter [Resellers & credits](./resellers-and-credits.md) | – |
| | **Shop & Payment** | The way to the shop, payment and currency settings, which are under **Shop** in the menu: **Open in Shop**, chapter [Shop, payments & newsletter](./shop-and-payments.md) | – |
| | **Integrations** | All external services at a glance | 4 |
| | **IPTV OS account** | Link the panel to an account on iptv-os.com (owner only) | 15 |
| **Streams and devices** | **Streaming** | Stream servers, output format, play certificate, stream health, title sync, status videos | 6 |
| | **Playlist & API** | Messages to customers, playlist links, limits, access text | 7 |
| | **Set-top boxes** | MAG portal and box security | 10 |
| | **Logos** | Logo library, chapter [EPG & logos](./epg-and-logos.md) | – |
| | **Transcoding** | The transcoding profiles, chapter [Live Streams](./live-streams.md), section 5.6, Transcoding | – |
| **Security** | **Protection**, **Origin protection**, **Countries**, **Blocked IPs**, **Blocked networks**, **Never block**, **User agents**, **Temporary bans**, **Networks** | chapter [Security](./security.md) | – |
| **Messages** | **E-mail** | Sending, templates, ticket mailbox | 8 |
| | **Notifications** | Telegram, e-mail, webhook, channel report | 9 |
| **System** | **Status** | Panel, main server, database and cache right now | 12 |
| | **Data & logs** | Database, how long logs and histories are kept | 11 |
| | **Changed settings** | Everything that differs from a new panel | 13 |
| | **Export / import** | Settings to a file and back | 14 |

Each section has its own address that you can bookmark, e.g.
`/settings#streaming`, `/settings#protection`, `/settings#system`,
`/settings#changed` or `/settings#transfer`. Old links still work:
`/settings#security` opens **Protection**.

Next to the security lists and **Changed settings** the menu shows how many
entries there are.

### 2.1 Search

Top right is the box "Search settings…". Type at least two letters: the panel
lists the matching settings by name, each with its section on the right. A
section whose name matches is listed with "Section". Click a hit (or press
Enter for the first one): the panel opens the section, scrolls to the setting
and marks the field for a moment. "No setting matches." means there is no
hit.

### 2.2 Saving

A bar sits at the bottom of the page. As soon as you change something it shows
**Unsaved changes** and "Save {n} changes". **Discard** puts everything back to
the saved state. If you changed something in another section and have not saved
it yet, that section shows a dot in the menu. The bar saves all sections at once.

Only the fields you changed are saved. What another admin saved meanwhile stays.
When you leave the page with unsaved changes in the bar, the panel asks "Leave
without saving?".

Some cards have their own button and save at once, without the bar: **Access
codes**, the TMDB key, everything in the **Domains** section, e-mail sending, the
e-mail templates, the notification channels, the channel report, the stream
servers, the play certificate, the status videos and the security lists.

> **Tip:** in a field of such a card, don't press Enter – click the card's
> button. Enter can trigger the bar.

---

## 3. General

### 3.1 Server

"Name, language and time zone of the panel. Stored in the database – part of
every backup."

| Field | Default | Meaning |
|---|---|---|
| **Server name** | IPTVOS | "Shown in IPTV apps, e-mails, notifications and the customer area (up to 60 characters)." |
| **Logo** | – | PNG (transparent) or JPEG up to 1 MB, square 256 × 256 px or wide 512 × 128 px. Replaces IPTVOS in the web player and the panel. **Upload** uploads the file; it is applied with the bar. |
| **Default language** | English | For new visitors, e-mails, notifications and the logs. Everyone can still pick their own language. |
| **Time zone** | UTC | "Days of statistics and reports, dates in apps, support hours." |
| **Release channel** | **Stable** | **Stable** (only tested releases) or **Beta** (new features earlier). Only the owner can change it. |

Below are the **Panel URL** and the **Stream URL**. They come from the server
configuration and cannot be changed here: "To change it, run the installer again
on the server with --domain &lt;name&gt;."

### 3.2 Access codes

The secret addresses of the admin and reseller panels. Described in the chapter
[Security](./security.md), section 6.

### 3.3 Lines and resellers

"Trials, sign-up, the reseller API and what new lines get."

| Field | Default | Meaning |
|---|---|---|
| **Test lines per day** | 5 | How many test lines a reseller may create per day. 0 = off. |
| **Running at the same time** | 20 | How many test lines of a reseller may run at the same time. 0 = no cap. |
| **Reseller registration** | on | "Anyone can create a reseller account on the reseller panel (/&lt;reseller code&gt;/register)." |
| **Group for self-registered resellers** | **Master Reseller (default)** | "A reseller that signs up on the reseller panel starts at the top level in this group." |
| **Credit refund window** | 30 minutes | A line deleted this soon after it was created or extended gives its credits back. 0 = never. |
| **Grace period of unpaid plans** | 3 days | How long an unlimited plan stays usable after a missed payment. Chapter [Resellers & credits](./resellers-and-credits.md). |
| **Adult channels for new lines** | **Show** | **Show**, **Lock with PIN** or **Hide completely**. Applies to newly created lines; each line can be changed on its own. |

The test line limits apply to resellers; the team has none. A reseller group
(**Settings › Reseller groups**) or a single account (**Permissions & Prices**)
can set its own.

### 3.4 Catalogue

"The guide for new channels and the language of movies and series."

| Field | Default | Meaning |
|---|---|---|
| **Link new channels to the guide automatically** | on | After every EPG import and channel import, channels without a guide get one. Chapter [EPG & logos](./epg-and-logos.md). |
| **Default content language** | **The library's language** | The TMDB language of a new movie or series category whose name has no language tag (`DE …`). Each category can have its own (**Streams › Categories**). |
| **A title in several languages** | **Each language** | **Each language**: "Players list every language of a film or series as an entry of its own, as before." **One per title**: "Players list a film or series once, in the language of the line. The other languages stay playable and are offered as versions by players that show them." A line can have its own setting. Chapter [Library](./library.md), section 5.5. |
| **Country of the age ratings** | **By the panel's language** | "Titles get this country's age rating from TMDB. A title the country has not rated gets the next best country's. It applies to titles loaded from now on; reload the details of older ones." **By the panel's language** takes the country of **Default content language**, else of the panel's language. Chapter [Library](./library.md), section 5.5. |

---

## 4. Integrations

"External services the panel works with. Keys and passwords are stored encrypted
in the database and are never shown again."

Each service is a card with a status (**Configured**, **Error** or **Not
configured**) and a **Configure** button that takes you to where you set it up:

| Service | Where you set it up |
|---|---|
| **E-mail sending** | **E-mail** (section 8) |
| **Ticket mailbox** | **E-mail**, chapter [Tickets & problem reports](./tickets-and-reports.md) |
| **TMDB** | right on the card (below) |
| **OpenSubtitles** | right on the card (below) |
| **Cloudflare** | **Domains** (section 5.2) |
| **proxycheck.io** | **Security › Protection**, chapter [Security](./security.md) |
| **11Pay payments (Beta)** | **Shop**, chapter [Shop, payments & newsletter](./shop-and-payments.md) |
| **Notification channels** | **Notifications** (section 9) |

For e-mail, TMDB, OpenSubtitles, Cloudflare and proxycheck.io the card also says when the
service worked last or, when the last use failed, the error and since when. For
Cloudflare it names what the token lacks, for example the permission Zone › DNS ›
Edit; for e-mail whether the server cannot be reached, does not encrypt, refuses
the login or an address. Only the owner sees the error word for word.

**TMDB** supplies posters and descriptions for movies and series. Enter the
**TMDB API key (v3)** right on the card and click **Save**; the panel checks it
with TMDB. If a key is already stored, the button reads **Replace key**;
**Remove** deletes it.

Below the key: **Requests per second** (default 10, at most 40) sets how fast
metadata is fetched; lower is gentler on TMDB, a large library then takes
longer. **Refresh metadata every** (default 0 = off) fetches every title again
after that many days; off, a title gets its metadata once and the **TMDB**
button on **Library › Movies** and **Series** fetches it again by hand.

**Matching rules** help where a file or playlist entry has a title TMDB does not
find. Enter the **Title of the file or playlist entry** as it stands in the file
name or the playlist: the panel reads it as the import does, so
`Quiet Valley (2018)`, `Quiet.Valley.2018.1080p.mkv` and
`DE | Quiet Valley (2018)` are the same rule, and for a series one of its
episodes' names will do. A rule with a year is for the title of that year only;
without one it is for every year. Case, accents and punctuation do not matter.
Under **Look it up by** choose **Search title** and enter the title to search
for instead (it may be a number, like `1917`), or **TMDB id** and enter the
number of the right title. Choose **Movie** or **Series** and click **Add
rule**. A name with no title in it is refused. A rule is used when a new title
is matched; titles that are matched already stay as they are.

**OpenSubtitles** supplies subtitles for movies and episodes (chapter
[Library](./library.md), section 5.2). The panel uses your own account at
opensubtitles.com; without one the card stays **Not configured** and nothing is
asked of the service.

How you get the key and the account:

1. Create an account at opensubtitles.com and confirm its e-mail address.
2. Signed in there, open **API consumers** in your profile menu and create a
   consumer. It shows an API key.
3. In the panel click **Configure** on the card and enter the **API key**, the
   **User name** and the **Password** of that account. **Save** signs in once to
   check them.

Key and password are stored encrypted and never shown again; to replace one,
fill only that field. **Test** reads what the account may download, with the
sign-in the panel has; it signs in anew only when the service no longer takes
that one. **Remove** in the window forgets key and account; subtitles that are
already there stay.

The card shows the **Account**, under **Downloads** how many of the account's
downloads in 24 hours are left and when it is full again, the **Languages
wanted** and what the panel fetches **By itself**. How many downloads an account
has is decided by OpenSubtitles (a free account has few, a VIP account many);
the panel reads the number from the account and never goes past it. Searching
costs no download. Every subtitle is downloaded once and stored on your server;
viewers never cause a download.

The account's downloads are never used up by a fault:

- **Each file is asked for once.** OpenSubtitles counts a download when it
  hands out the download link, not when the file arrives. If the file then does
  not come, the panel keeps the link (it is good for three hours) and reads that
  same link again, after 10 minutes and then with growing gaps, which costs
  nothing. By itself it never asks for the same file a second time; only
  **Take** on the title's page does.
- **Three failures in a row stop it.** Whatever the fault is (files that do not
  arrive, files that are no subtitles, errors of the service), after three in a
  row the panel fetches nothing by itself for six hours and the card says so:
  "Fetching by itself is stopped until … after several failures in a row: …".
  **Test** lets it try again at once; if the fault is still there, the next
  failure stops it again.
- **Sign-ins are counted.** If OpenSubtitles accepts the sign-in but refuses its
  token, the panel asks nothing of it for an hour. By hand and by itself
  together it signs in at most ten times an hour (the service allows 30).
- **The service's numbers count.** What is left and when the account is full
  again are taken from OpenSubtitles' own answers, also when your server's clock
  is wrong. While the panel does not know what is left, it asks (that is free)
  before it takes anything. Only downloads the service counted go against
  **Downloads per day by itself**.
- **Two panel processes** on one database do the work once.

Subtitles are stored compressed in the panel's database and are part of its
backup. A subtitle of a whole film (about 100 KB of text) takes about 40 KB
there, so 1,000 subtitles add about 40 MB to the database and to a backup,
50,000 about 2 GB.

In the window:

| Field | Default | What it does |
|---|---|---|
| **Languages wanted** | none | At most 8, in order: the first is fetched first. **Add a language …** adds one, the arrows change the order. |
| **Fetch missing subtitles by itself** | off | "New movies and episodes on your stream servers get the subtitles they lack in the wanted languages. Titles that are already there are left alone; viewers never cause a download." |
| **Libraries** | none | "Only new titles of these libraries." |
| **Downloads per day by itself** | 0 | "0 = half of what the account may download in 24 hours." |
| **Kept for use by hand** | 0 | "The panel stops fetching by itself when only this many downloads are left. 0 = a tenth of the account's downloads, at least 5." |
| **Machine translations too** | off | "Off: subtitles marked as machine-translated are never fetched by itself." |

By itself the panel searches by the title's TMDB or IMDb number and takes the
best file it finds for a language: uploads of trusted uploaders first, then the
most downloaded. It takes a language's whole text only: a **Forced** subtitle
(only the foreign-language parts), in the file or added, does not count as the
language being there, and a forced file is not fetched for it. A title without
such a number is not searched.
When the account has no downloads left, it waits until the limit is back. A
title nothing was found for is asked about again after one day, then after 3,
7, 14 and every 30 days. Titles of adult libraries are never sent to the
service.

---

## 5. Domains

### 5.1 Domains

"Your own domains and the ones of this installation, each with its purpose."

The table shows **Domain**, **Used for** and **Status**. The panel
checks every domain by itself: healthy ones every 15 minutes, failing ones every 2
minutes.

| Status | Meaning |
|---|---|
| **OK** | This panel answers on the domain over HTTPS, directly or through Cloudflare. |
| **No DNS record** | There is no DNS record for the domain. |
| **Points elsewhere** | The record points to another server, and this panel does not answer there. |
| **Certificate problem** | HTTPS does not work or the certificate is expiring. |
| **Not reachable** | Nobody answers on this domain, or Cloudflare does not reach this server. |
| **Another service answers** | Something answers, but not this panel, for example another web server or the old server after a move. |
| **Not checked yet** | The first check is still to come. |

Per row under **Actions**: **Check now**, **Check Cloudflare** (what Cloudflare's
proxy in front of this domain does to customers; [Security](./security.md),
section 4.1), **Update DNS record** (only with Cloudflare DNS), **Edit** and
**Delete**. For a stream server's domain and for a domain that is switched off
the entry reads **Check: proxied by Cloudflare?**: the panel does not answer on
such a name, so it tells only whether Cloudflare proxies it.

**Add domain** (owner only):

| Field | Meaning |
|---|---|
| **Domain** | "Only the name, e.g. cms.example.com – no https:// and no path." |
| **Used for** | one or more purposes, see below |
| **Note** | free text, up to 300 characters |
| **Enabled** | The panel does not use a disabled domain. |
| **Manage the DNS record with Cloudflare** | The panel creates the record (section 5.2). |

The purposes:

| Purpose | Meaning |
|---|---|
| **Panel** | "Admin and reseller panel. Once set, the panels answer only on panel domains. Not indexed by search engines." |
| **Customer area** | "Customer area and web player (/account)." |
| **Shop** | "/" opens the shop; the panels are not reachable on this domain. Cannot be combined with **Panel**. |
| **Login DNS** | "The address customers enter in their apps." |

> **Note:** without a panel domain, the admin and reseller panels answer on every
> domain (behind their access code). As soon as a domain has the **Panel**
> purpose, they answer only on panel domains – and always on the public address
> and the server's IP, so you never lock yourself out. Resellers also use their
> own domains. The domain you are signed in through is marked "you are here".

### 5.2 Cloudflare DNS

"Let the panel create and update the DNS records of your domains. A new record is
"DNS only"; if you switch one to "Proxied" in Cloudflare, it stays that way." Only
the owner sets this up:

1. At Cloudflare, under My Profile › API Tokens, create a token with the
   permission Zone › DNS › Edit for your zones. If you fill in **Client IP
   Address Filtering** there, allow the address of the main server.
   Optional, for the Cloudflare check ([Security](./security.md), section 4.1):
   Zone Settings and Bot Management with Edit, so that the panel can read the
   zone's settings and fix a fault with one click, and Cache Rules and Zone WAF
   with Read. Without them the token stays enough for the DNS records; the
   check then names what it could not read.
2. Enter it under **API token** and click **Connect**. The panel checks that the
   token sees your zones and the DNS records of at least one. The card shows
   **Connected** and the zones it found, and names the zones (of the first 50)
   whose records the token may not read: their domains cannot be managed here.
   Whether the token may also change records shows at the
   first change; if not, the card names the missing permission.
3. Under **Main server IP** enter the public address of the main server. Empty =
   the address from the server configuration.

**Connection problem** on the card means that the token is stored but does not
work any more; the reason is below it.

After that you can tick **Manage the DNS record with Cloudflare** on any domain.
**Disconnect** removes the connection.

When you untick it or delete the domain, the panel deletes the record at
Cloudflare only if it created it. A record that was already there is pointed to
the main server and stays. For records managed before version 2.0.4 the panel does
not know this; it leaves them, and you delete them at Cloudflare if you no longer
need them. If Cloudflare refuses the deletion, the page says so after you delete the
domain; then delete the record there.

Putting Cloudflare's proxy in front of the panel (orange cloud) is a separate
step, see [Security](./security.md), Origin protection.

### Example: domains for "Muster TV"

1. **Add domain**: `panel.example.com`, **Used for** **Panel** and **Customer
   area**.
2. `tv.example.com`, **Login DNS**.
3. Wait until both show **OK**, or click **Check now**.

The address viewers play from is the play domain of the stream servers
(section 6.3).

### 5.3 Public status page

Under **Panel › Public status page** (it was a switch under **General** before):
the page at `/status` on or off, **Check every** (1–15 minutes, default 5),
**Public after** (5–60 minutes, default 10), **Stream servers as one row**, and
each component's public name, place and visibility. Chapter [Status page &
maintenance](./status-page.md).

---

## 6. Streaming

The cards **Stream servers** and **Play certificate** only appear while the
2.0 stream engine runs on your panel (chapter [Servers](./servers.md)).

### 6.1 Stream servers

"How new viewers are spread over the servers of a channel."

| Field | Effect |
|---|---|
| **Viewer distribution** | **By free capacity** or **In turn** (chapter [Servers](./servers.md), section 7). Applies to every channel that has none of its own. |
| **Viewers without the panel** | **End at once (0)** or 1 to 10 minutes, default **5 min**. "A load balancer that loses the panel lets nobody new in. Viewers who are watching keep playing this long, so a restart or an update of the panel does not drop them; then they end. 0 ends them at once." |
| **Open the backup early** | Switch, on. "When a channel starts and its main source sends nothing for 1.2 seconds, the first backup is opened beside it; whichever has a picture first plays. Only when the provider has a free connection for it." |
| **Change source when the picture freezes** | Switch, on. "When the picture of a running channel stands still or its sound is gone for about half a minute, the next source is opened beside it. It takes over only when its picture moves and it has sound. Only when the provider has a free connection for it. The same goes for a source that delivers damaged data all the time (in 10 of 60 seconds): the next one takes over only when its data is clearly cleaner." |
| **Start buffer** | **Automatic** (default), **Off**, or **2**, **3**, **5** or **8 seconds**. "A new viewer of a running channel gets this many seconds at once, so a player that fills its buffer before it plays shows the picture right away and keeps that reserve. The viewer stays about that far behind live. Automatic: 3 seconds, 5 for players built on FFmpeg, none for VLC. Off: a viewer starts at the newest keyframe. A channel can have its own value in its advanced options. Update your stream servers for this." More in chapter [Live Streams](./live-streams.md), section 5.6. |
| **Live pictures** | Switch, on. "Shows a small still picture of every running channel in the live streams list and the channel editor, renewed about every 45 seconds, less often on a server with many channels. It is made from what the server is already playing: no provider connection is opened and no channel is started for it. Adult channels and channels delivered as Direct stream have none." More in chapter [Live Streams](./live-streams.md), section 3. |
| **Delivery speed of movies and episodes** | **As fast as the player reads** (the default on every panel), **3 × the bitrate**, **5 × the bitrate** or **8 × the bitrate**. "Keeps a program that downloads whole files from filling your servers' network line and makes copying the library slow. With a multiple, a movie still starts at once and a skip is as fast as before: its first three minutes go out as fast as the player reads, then it is sent at this multiple of its own bitrate, per viewer. Only files imported into your library are slowed, because the panel has measured their bitrate; titles passed on from a provider are not. Never slowed: previews in the panel, restream lines and copies between your own servers." More in chapter [Library](./library.md), section 4.2. |

**Save** asks "Change the viewer distribution?": "New viewers follow the new
setting at once; viewers already watching are not moved." There is no
question when you only changed **Live pictures**, the **Start buffer** (it
applies from the next viewer on) or **Delivery speed of movies and episodes**.
A new value of **Viewers without the panel** or of the delivery speed reaches
the load balancers within a second; the speed also applies to movies that are
being sent at that moment.
There are no default servers: every live channel names its own (chapter
[Live Streams](./live-streams.md), section 5.7).

### 6.2 Output formats

"What players get. Apps choose .ts or .m3u8 themselves (in their settings or the
playlist); here you decide what each of them receives."

| Field | Default | Choices |
|---|---|---|
| **Apps asking for .ts get** | MPEG-TS | **MPEG-TS stream** or **HLS (as set below)**. "Only switch to HLS if a player has trouble with it." |

### 6.3 Play certificate

So that viewers reach the stream servers over HTTPS under a name of your own,
the panel gets a certificate from Let's Encrypt and sends it to every server.

| Field | Effect |
|---|---|
| **Play domain** | The names viewers reach the stream servers at, separated by spaces, e.g. `play.example.com`. No wildcards (`*.`) and no IP addresses. Empty: no certificate. |
| **Certificate authority** | **Let's Encrypt** or **Let's Encrypt staging (test certificates, not trusted)**. When it shows **Set on the server (ENGINE_ACME_DIRECTORY)**, it is fixed in the panel's configuration. |

**Save** asks "Change the play certificate?"; the panel requests the
certificate at once. The state: **Valid** (with "Expires {when}"), **Renewal
failed** (with "Last attempt {when}: {error}"), **Waiting for a server** (no
stream server connected) or **Off**.

For it to work:

1. At your DNS provider, add A records for each name pointing to your stream
   servers, e.g. `play.example.com` to `203.0.113.10` and `203.0.113.11`.
2. Port **80** of every server must be reachable from the panel and from the
   internet: the certificate authority checks the name over port 80, and the
   panel first checks that every connected server shows the answer.
3. When a server sits behind NAT or a proxy, give it a **Play address** of its
   own with its name or IP address.

The panel renews the certificate 30 days before it expires. When that fails
with 21 days or less left, it sends "The play certificate for {domain} could not
be renewed …" to your notifications once a day; the dashboard shows the days
left amber below 30 days and red below 21 days. A newly connected server gets the
certificate at once.

### 6.4 Stream health

When a channel counts as unstable. Described in the chapter
[Incidents & restream](./incidents-and-restream.md), section 4.

### 6.5 Title sync

**Check provider names** (default: every hour): how often the panel fetches the
channel names from the provider to pick up renames. **Off** or every 1, 3, 6, 12
or 24 hours. "Only providers that have channels with title sync are fetched."
Chapter [Live Streams](./live-streams.md).

### 6.6 Status videos

"What a player shows instead of an error: a short video that tells the viewer
what is going on. Switched off: the error as before."

There is one video each for **Subscription expired**, **Line blocked**, **Too
many devices**, **Not allowed here**, **Channel offline** and **Maintenance**. Each
can be switched on or off. **Preview** plays it, **Upload** replaces it with your own,
**Standard** brings back the one that ships with the panel.

**Channel offline** plays when no source of a channel has worked for 20 seconds,
or no stream server can take the viewer. While announced maintenance of the live
channels or stream servers runs, **Maintenance** plays instead. Channels that
work play as always. From time to time, and once the channel is back, the
video ends and the player connects again. Restream lines get the error, so that the server behind them
can go to its backup.

Own videos: MPEG-TS (.ts) with H.264 and AAC, ideally 10–30 seconds, up to 30 MB.
The standard videos speak English, German and Turkish.

### 6.7 Reach watch

"Notices when the viewers of one network stop arriving at a stream server while
others still do." The findings are under **Monitor › Reach** (chapter
[Servers](./servers.md), section 11).

| Field | Default | Meaning |
|---|---|---|
| **Watch the servers' reach** | on | Off: the arrivals are still counted, but nothing is found and nobody is told. |
| **Drop: watched from** | 20 | Viewers a country or network usually has on the server before a drop of those who are watching counts. |
| **Drop** | 90 % | How far below its usual number the last 5 minutes must be, while the server's other viewers stay. |
| **Arrivals: judged from** | 10 | Lines of a network sent to the server within ten minutes before it is judged. |
| **Arrivals: missing** | 50 % | Share of these lines that did not arrive. |
| **Arrivals: missing lines** | 5 | At least this many lines must be missing. |

Lower numbers find smaller networks, and more chance with them.

---

## 7. Playlist & API

### 7.1 Messages to customers

"Shown by IPTV apps (account info / message), as a banner in the web player and
once per text on the screen of set-top boxes."

| Field | Default | Meaning |
|---|---|---|
| **Message to all lines** | empty | E.g. maintenance or new channels, up to 500 characters. Empty = no message. |
| **Expiry notice** | 7 days | Lines see a notice this many days before they expire. 0 = off. |
| **E-mail resellers about expiring lines** | on | "Daily at 09:00, each reseller gets the list of their lines within the notice period (needs SMTP)." If the panel was off then, later that day, until 20:00 |

A set-top box shows the **Message to all lines** and the expiry notice once each,
the expiry notice in the language of the line. Only a changed text or a new expiry
date appears again. A message to certain boxes only: chapter
[Lines](./lines.md), "Message to the box".

**Send reseller reminders now** sends these e-mails at once, even when the switch
is off.

### 7.2 Playlist & API security

"Limits for M3U downloads, the Xtream Codes API and stream links."

| Field | Default | Meaning |
|---|---|---|
| **Allow M3U download (/playlist/… and get.php)** | on | Off: lines can only log in via the Xtream Codes API. "Full M3U files are the easiest thing to share and resell." |
| **Movies and series in the M3U playlist** | on | The playlist also lists the library's movies and every episode of its series, after the channels and VOD streams, each under its category. Off: channels and VOD streams only; the Xtream Codes API lists the library either way. |
| **Announce radio stations to apps as radio** | off | The player API gives channels marked as **Radio station** the type `radio_streams` instead of `live`. Apps with a radio section show them there; apps without one then no longer list them. |
| **Stream links in playlists** | **Encrypted (recommended)** | see below |
| **Playlist link style** | **New style (default)** | What the links handed out look like. "The server answers both styles whatever you choose." |
| **M3U downloads** | 30 per line / hour | Also applies to EPG downloads. 0 = off. |
| **Player API requests** | 300 per IP / minute | 0 = off. |

The three kinds of **Stream links in playlists**:

| Choice | What a link looks like | What for |
|---|---|---|
| **Encrypted (recommended)** | `/play/<token>/m3u8` | No username or password in the link, cannot be guessed. Dies when the line password changes. |
| **Legacy (username/password in the link)** | `/live/<user>/<password>/<id>.m3u8` | Readable by anyone who sees the playlist. Only for old players. |
| **Encrypted, expiring** | `/play/<token>/m3u8` | Like the encrypted links, but they can only be opened for the **Playlist link lifetime** (chapter [Security](./security.md)). After that the player has to load the playlist again. Exception: the channels in the lists of receivers (**More devices**, Enigma2) keep links that neither expire nor are bound to a connection, because a receiver loads its list once. |

Under **Playlist link style** you choose **New style (default)**
(`/playlist/<user>/<password>/m3u_plus`) or **Legacy (get.php)**
(`/get.php?username=…`). Use the second only for players that cannot open the new
style.

#### Addresses of older panels

"Receivers, Enigma2 plugins and old apps that were set up on another panel go on
asking under these addresses. Switch on only what is still used: each one is
another address that takes a line's user name and password."

| Switch | Default | Meaning |
|---|---|---|
| **/panel_api.php** | off | "The line, the server and the whole catalogue in one answer, for old apps. Each request counts as a playlist download." The limit is **M3U downloads**. |
| **/enigma2.php** | off | "Lists of channels and movies for Enigma2 plugins. Answers only while M3U download is allowed." |
| **/epg/&lt;user&gt;/&lt;password&gt;** | off | "The EPG (xmltv.php) with the login in the address; with /gz at the end as a packed file." |
| **/player_api/&lt;user&gt;/&lt;password&gt;/&lt;action&gt;** | off | "The player API (player_api.php) with the login in the address." |

All four are off after the installation and after the update: a panel that never
had customers of another panel needs none of them. Under each switch you see how
often it was asked, for example "12 requests in the last 30 days" or "No requests
in the last 30 days". "Counted are requests of lines that signed in, also while an
address is off." So after a move you see within a few days which ones your
customers still need, and later which ones you can switch off again.

A request over one of these addresses is treated like one over the address it
stands for: the same sign-in, bans, limits, adult content rules and restrictions
of the line apply. While an address is off it answers "This address is switched
off on this server." to everybody, and a receiver that goes on asking there with
an old password locks no line and gets no address banned.

`epg` and `player_api` cannot be chosen as a new access code. A panel whose
access code already is one of them keeps it, and it goes on opening the panel;
the address of the same name then cannot be used on that panel.

### 7.3 Access text

"What Copy access on a line gives to pass on to the customer, one text per
language of the line. Resellers can write their own. The panel sends nothing."

| Field | Meaning |
|---|---|
| **Language** | The language you write the text for. "A line gets the text of its own language." A language without a text of yours uses the built-in text. |
| **Text** | Plain text, up to 2000 characters, with the placeholders below. |
| **App links** | Up to 500 characters. "What {apps} stands for in every text, also in the resellers' own." |
| **Preview** | The text "Filled in for a line that does not exist." It follows what you type. |

| Placeholder | Stands for |
|---|---|
| `{server}` | The address the customer connects to (a reseller's DNS for its lines). |
| `{username}`, `{password}` | The line's login. Empty on MAG lines. |
| `{m3u}` | The M3U Plus link. Empty on MAG lines and while playlists are off. |
| `{portal}` | The portal address of a MAG line. Empty on other lines. |
| `{expiry}` | The day the line ends. Empty on a line that never expires. |
| `{package}` | The name of the line's package. |
| `{apps}` | The **App links**. |

A row of the text whose placeholders are all empty for a line is left out, so one
text serves lines with a login and MAG lines. **Use the built-in text** empties
the field; **Save** then goes back to the built-in text for that language.

The text is used by **Copy access** and **Share** in a line's **Access** dialog
(chapter [Lines](./lines.md), section 4). A reseller writes its own under **My
Account › Access text**; without one, its lines use yours.

---

## 8. E-mail

The section has three parts: **Outgoing mail**, **E-mail templates** and **Incoming
mail**. Incoming mail (the ticket mailbox) is described in the chapter
[Tickets & problem reports](./tickets-and-reports.md).

### 8.1 Outgoing mail

Only the owner sets up e-mail sending. It is the mail server "the panel sends all
e-mails with". Without it there are no confirmation and password e-mails, no
reseller reminders and no notifications by e-mail.

| Field | Meaning |
|---|---|
| **Provider** | **Own SMTP server**, Resend, Mailgun, Brevo or Amazon SES |
| **SMTP server**, **Port** | Address and port of your mail server (default 587) |
| **Encryption** | **STARTTLS (port 587, recommended)**, **SSL/TLS (port 465)** or **None (local test servers only)** |
| **User name**, **Password / API key** | Access to the mail server. A stored password stays if you leave the field empty. |
| **Sender** | The address the e-mails come from |

With Resend there is only an **API key** instead of the SMTP fields. **Save**
applies the settings.

Check them with **Test e-mail**: enter an address under **Send to** and click
**Send test e-mail**. That also works before saving. Below it the card lists what
the panel uses e-mail for.

**E-mails that were not sent** lists the last 30 days (at most 500): **When**,
**Recipient**, **E-mail** and **Reason**, the mail server's answer. The panel does
not send them again; **Clear list** empties the list. The ones of a newsletter are
shown with the newsletter.

### 8.2 E-mail templates

"The e-mails your customers get – change the text per language, with
placeholders, in your logo and colour."

| Template | When |
|---|---|
| **Confirm e-mail address** | after signing up in the customer area |
| **Reset password** | a customer forgot their password |
| **Invitation** | you created a customer account in the panel |
| **Access data after payment** | an order in the shop has been paid |
| **Line expires soon** | reminder before the line expires |
| **Unfinished order** | a customer abandoned the checkout |
| **Reward earned** | a referred customer ordered for the first time |

Each card shows **Default** or which languages you changed. **Edit** opens the
editor:

1. Choose the **Language**.
2. Change **Subject**, **Text** and **Button label**. "An empty line starts a
   paragraph; links become clickable; {{link}} alone on its own paragraph becomes
   the button."
3. Insert placeholders such as the customer's name with a click.
4. The **Preview (example values)** shows the e-mail on desktop and phone.
5. **Send me a test** sends it to you, **Save** applies it, **Back to the
   default** discards your version. If you choose another language or close the
   editor before saving, the panel asks "Leave without saving?".

Logo and colour of the e-mails come from the **Own portal for MAG and Smart STB**
card in the **Set-top boxes** section (section 10.1), not from the logo in the
**General** section.

---

## 9. Notifications

"Get problems and events on Telegram, by e-mail or as a webhook. Problems are
reported once they last (CPU 5 min, offline 2 min), and again when they are
solved."

### 9.1 Adding a channel

**Add channel**, then choose the **Type**:

| Type | Fields |
|---|---|
| **Telegram** | **Bot token**: "Create a bot with @BotFather in Telegram and paste its token." **Chat ID**: your user, group or channel ID. "Send the bot a message first." |
| **E-mail** | **Recipients**. Needs e-mail sending (section 8.1). |
| **Webhook** | **URL**: "Receives a JSON POST for every event." **Signing secret (optional)**: signs the body in the header `X-IPTVOS-Signature: sha256=<HMAC>`. |

Add a **Name** and the **Events** the channel gets:

| Event | When |
|---|---|
| **Server problems** | Offline, CPU, memory, disk, stream server, EPG, provider – and when solved (on by default) |
| **Channel failures** | A channel switched to a backup source, or all sources are down (on by default) |
| **Payments** | Payment received; paid orders that could not be delivered |
| **Support tickets** | A reseller opened a ticket or replied. |
| **New requests** | A reseller or customer requested a movie or series. |
| **Problem reports** | Someone reported a problem with a channel or title. |
| **Security** | An IP was blocked after failed logins. Account sharing and suspicious MAG boxes come through here too. |
| **Expiring lines** | Daily at 09:00: lines that expire within 3 days; if the panel was off then, later that day, until 20:00 |

Each row shows how many events the channel gets and when it sent its last
message. **Send test** sends a sample. When editing, you switch a channel off and
on with **On**.

### 9.2 Channel report

"Problems of single channels (frozen, looping, backup source, down) are collected
and sent as one report – one message and one incident – instead of one message
per channel. Server problems and mass outages are still sent at once."

- **Report every** 15, 30 (default), 60 or 120 minutes, or **Off**.
- **Problems before a channel is listed** (default 5): a channel is in the report
  if it had this many problems in the last hour. A channel that is down is always
  listed. You save this number with the card's button.

### Example: Telegram for server problems

1. In Telegram, create a bot with @BotFather, copy the token and send the bot a
   message.
2. **Add channel**, **Type** **Telegram**, **Name** "Phone", enter **Bot token**
   and **Chat ID**.
3. Under **Events** tick **Server problems**, **Channel failures** and
   **Security**, then **Create**.
4. **Send test**. If the message arrives, the channel is ready.

---

## 10. Set-top boxes

### 10.1 Own portal for MAG and Smart STB

"Live TV with guide and catch-up, movies and series with continue watching –
designed for the remote control and branded with your name."

At the top is the **Portal URL** to copy. "Enter this address as "Portal 1" on
the box (Settings › Servers › Portals) or in Smart STB." If **Own portal URL per
line** is on (10.2), this shows the **Shared portal URL**; the address for a box
is then on its line (chapter [Lines](./lines.md)).

| Field | Meaning |
|---|---|
| **Name** | Name in the portal, up to 60 characters |
| **Accent colour** | default `#3b82f6` |
| **Portal host** | "Host used in MAG portal URLs instead of the panel address, e.g. mag.example.com. Empty = the panel address." |
| **Logo URL** | `http(s)://…` or a path starting with `/` |
| **Own design (CSS)** | your own CSS for the portal |

The e-mail templates and the newsletter use this logo and colour too.

#### Search, settings and tracks in the portal

The start page of the portal has **Search** and **Settings** next to live TV,
movies, series and favourites.

- **Search** finds channels, movies and series by name. The viewer types on a
  keyboard on the screen (the digits of the remote type too, the red key
  deletes); results come from two characters on while typing, up to 8 of each
  kind. Adult content only shows for lines that see it without a PIN, titles
  held by the line's age lock once its PIN has been entered.
- **Settings** belong to the box and are kept on your panel, so they are still
  there after a restart: **Language**, **Preferred audio language**,
  **Preferred subtitles**, **Channel list** (**Normal** or **Large**), **Clock**
  (**24 hours** or **12 hours**), **Time zone** (**Of the box** or **Of the
  provider**, which is your panel's), **Picture** (**Fit**, **Zoom**,
  **Optimal**, **Stretch**) and, on lines whose adult content is locked with a
  PIN or that have an age lock, **PIN for locked content** to change it. A first PIN is set in the panel,
  not at the box.
- While something plays, the blue key opens **Audio, subtitles, picture**: the
  audio track and the subtitles among those the stream has, and the picture.
- A movie that is there in several languages has a row **Language** on its
  page and as the first row behind the blue key. Changing it while the movie
  plays goes on in the other language from the same position. Series do not
  have this row yet.

The audio and subtitle choice and **Picture** use the player of a
MAG-compatible box; in an emulator or a browser they depend on what it offers.

#### Emulators and older boxes

Emulators and apps sign in the same way as a MAG box: with the **Portal URL of
this line** and the MAC of the MAG line. There is no password.

- **Portal URL:** the address from **Access** on the MAG line,
  `http://<panel>/s/<key>/c/`. `…/s/<key>/stalker_portal/c/` works too. The
  shared address `http://<panel>/c/` (or `…/stalker_portal/c/`) only works
  while **Own portal URL per line** (10.2) is off.
- **MAC:** the MAC address stored on the MAG line, e.g. `00:1A:79:12:34:56`.

The same URL serves two kinds of clients:

| Kind | Clients | What the customer sees |
|---|---|---|
| HTML portal | MAG and TVIP boxes, Stb Emulator for Windows, StbEmu (Android), Smart STB | Your own portal (name, logo, colour from 10.1) in the browser of the box or emulator |
| Stalker protocol | Formuler / MYTVOnline in portal mode, TiviMate ("Stalker portal" playlist), OTT Navigator, IPTV Smarters (Stalker login), StbEmu in internal-portal mode | The app's own interface; it adds the API path to the URL itself |

In **Stb Emulator for Windows** the customer adds a portal with "+", enters the
portal URL and the MAC and chooses a MAG device profile (e.g. MAG250). In
TiviMate they add a "Stalker portal" playlist with URL and MAC.

**Which MAC the portal uses.** The HTML portal takes the MAC from the box itself;
if the box or emulator does not report it, from the `mac` cookie that boxes and
emulators send; in a desktop browser from `?mac=` in the address
(`…/c/?mac=00:1A:79:XX:XX:XX`).

**Binding.** At the first sign-in the line is bound to the serial number and
hardware ID of the box or emulator (**Bind each MAC to its first box**, 10.2).
Another emulator with the same MAC is then refused. To move the line to a new
box or emulator, click **Unbind** under **Devices** in the **Access** dialog of
the line (chapter [Lines](./lines.md)). With **Only real set-top boxes** on, the
HTML portal refuses emulators and browsers that report no serial number; apps
on the Stalker protocol are not affected.

**"Device not activated" with `?` instead of a MAC.**
The portal found no MAC. Usually the URL is wrong: enter the portal URL of the
line (`…/s/<key>/c/`) of this panel. If the URL is right, update the panel:
older versions did not find the MAC in some emulators.

**"Device not activated" with a MAC.**
No MAG line has this MAC, or the line has a different portal URL. Compare the
MAC and the portal URL in **Access** of the line.

**"This portal address is not valid for your box."**
The box uses the shared `…/c/` while **Own portal URL per line** is on. Enter
the portal URL of the line (`…/s/<key>/c/`).

Before sign-in the portal shows these messages in the **Default language** of
the panel; in German they read "Gerät nicht freigeschaltet" and "Diese
Portal-Adresse gilt nicht für Ihre Box."

### 10.2 Box security

"How MAG boxes sign in and stay bound to their line."

| Switch | Default | Meaning |
|---|---|---|
| **Only real set-top boxes** | off | "The portal only signs in boxes that report their serial number and hardware ID; desktop browsers are refused." |
| **Bind each MAC to its first box** | on | "After the first sign-in only that box (serial number and hardware ID) can use the MAC. Copies on other boxes or emulators are refused." |
| **Own portal URL per line** | on | "Every MAG line gets a secret portal address (…/s/&lt;key&gt;/c/) and its boxes sign in only there: a guessed or copied MAC is worthless without the URL." |

The panel recommends "On" for **Only real set-top boxes**, but the default is
off. Turn it on if your customers only use real boxes.

---

## 11. Data & logs

The section has two cards: **Database** and **Logs**.

### 11.1 Database

"PostgreSQL {version}, running since {since}". At the top are three figures:

| Figure | Meaning |
|---|---|
| **Total size** | How much space the whole database takes. |
| **Connections** | Open connections and the most the database allows, e.g. `12 / 100`. |
| **Of it logs** | How much of it the logs below take together. |

Below, under **The biggest tables**, the panel lists the tables that take the
most space, each with a bar, its size and its number of entries.

### 11.2 Logs

"How long logs and histories are kept. Older entries are deleted automatically
every 6 hours."

| Log | Default |
|---|---|
| **Audit log** | 90 days |
| **Finished requests** | 180 days |
| **Closed problem reports** | 90 days |
| **Watch history of the lines** | 7 days, off |
| **Line IP history** | 30 days |
| **Refusals** | 30 days |
| **Events** | 14 days |
| **Statistics (servers)** | 400 days |
| **Statistics (channels)** | 400 days |
| **Statistics (movies and series)** | 400 days |

Each row shows the number of entries, the size and the oldest entry. Under
**Keep** you set 0 to 3650 days; "0 days = keep forever." The three statistics
rows share one value: change one and the others change with it. **Refusals**
(chapter [Security](./security.md), section 5.9) takes 1 to 365 days, **Events**
(chapter [Events, alert thresholds, logs](./events-and-logs.md)) 1 to 90 days.

**Watch history of the lines** has a switch, **Record**, and is off at first. Once on, the
panel records which channel, movie or episode each line watches, when it began
and for how long. It holds no IP address, no channels in adult categories and
no titles of adult libraries or assigned to an adult category. You set 1 to
365 days. You find it in the line's **Actions** menu. Switched off,
nothing new is recorded; what is there goes after the days set, or at once with
**Empty this log**. What your customers watch is personal data: record it only if
you need it and may do so, and tell them.

- **Clean up now** deletes everything older than set right away.
- **Empty this log** (owner only) deletes a log completely.

---

## 12. Status

The state of the panel itself, on four cards. The figures reload every 15
seconds. Each card that checks something shows **OK** or **Not answering** (or
the error it got).

| Card | Shows |
|---|---|
| **Panel** | **Version**, **Running since**, the Go version |
| **Main server** | **CPU ({n} cores)**, **Memory**, **Disk** (each as a bar with percent), **Load (1 min)**, **Up since**. "No figures for the server yet." while there are none. |
| **Database** | **Total size**, **Connections**, the PostgreSQL version, **Up since**. "Tables and logs →" opens **Data & logs**. |
| **Cache (Redis)** | **Memory**, **Keys**, the Redis version, **Up since** |

The bars turn orange from 75 % and red from 90 %. Load balancers are not on
this page: "Load balancers and their figures:" links to **Servers** (chapter
[Servers](./servers.md)).

---

## 13. Changed settings

"Everything that differs from a new panel, with the default value." Each row
shows the name of the setting, its section (a click opens it), its current
value and "default: …". The menu entry shows how many settings are changed. If
nothing is changed: "Every setting has its default value."

- **Reset** next to a setting fills in its default.
- **Reset {n} to default** at the top fills in the default for every listed
  setting at once.

"Reset fills in the default; it applies with Save. The server name, language,
time zone, release channel and access codes are not reset together." These
settings have no **Reset** button here either; you change them under
**General**.

---

## 14. Export / import

### 14.1 Export settings

"A JSON file with this page's settings, to keep or to set up another panel the
same way. Access codes and the logo stay here. Mail accounts, notification
channels and security lists are not in it." The release channel is not in it
either. **Download** saves the file as `iptvos-settings-<date>.json`.

### 14.2 Import settings

"Pick an exported file: you see what would change and choose what to take
over."

1. Click **Choose file** and pick an exported file.
2. The panel lists every setting the file would change ("{name} changes {n}
   settings:"), each with the current and the new value. **Server name**,
   **Default language** and **Time zone** are unticked at first.
3. Untick what you do not want to take over.
4. Click **Take over {n}**. The values are now in the form, not yet saved.
5. Click "Save {n} changes" in the bar at the bottom.

A file that is not an export is refused: "This is not an IPTV OS settings
file." If nothing differs, the panel says so: "{name}: every setting is the same
as here."

### Example: a second panel like "Muster TV"

1. On the panel of "Muster TV", **System › Export / import**, **Download**.
2. On the new panel, the same section, **Choose file**, pick the file.
3. Leave **Server name** unticked, **Take over {n}**, then save with the bar.
4. Set up e-mail, notification channels and the security lists again; they are
   not in the file.

---

## 15. IPTV OS account

"Link this panel to your account on iptv-os.com." Only the owner sees this
section (**Panel › IPTV OS account**, address `/settings#account`).

Linking is optional: the panel works fully without an account. The IPTV OS
module store needs a linked panel. **A panel that is not linked sends nothing
to IPTV OS** – not at its start, not once a day, not when you open this page.
Right after the installation the dashboard shows **Link this panel to your IPTV
OS account** with the same button; **Hide** (×) removes the note.

### 15.1 Linking

1. Click **Link to your account**. The panel asks iptv-os.com for a code and
   shows it under **Code** (8 letters, e.g. `BCDF-GHJK`), valid for 10 minutes.
2. Click **Open iptv-os.com** and sign in. If you open the site separately,
   go to [Your account](https://iptv-os.com/marketplace/account) › **Your panels**
   › **Link a panel**, enter the code and click **Continue**.
3. Compare the code and **Panel ID** with the ones on your panel. Check the
   version and the originating address. Only approve a request you started.
   Click **Link this panel** or **Decline**. Confirm your e-mail address first.
4. This page updates by itself and shows **Linked**, the **Account**, since when,
   the **Last report** and the **Panel ID**.

Your password is never entered in the panel. **Cancel** drops an open code.

### 15.2 What a linked panel sends

The report holds only these fields; it goes once a day and when you click
**Report now**, over https:

| Field | What it is |
|---|---|
| **Panel ID** | A random ID made for this installation |
| **Version** | The installed IPTV OS version |
| **Modules** | The paid modules active on this panel |
| **Lines** | How many lines, and how many of them are active |
| **Resellers** | How many reseller accounts |
| **Stream servers** | How many active stream servers |
| **Viewers** | How many viewers watch right now |

Never sent: names, e-mail addresses, line usernames or passwords, channels,
content, viewers' data or the panel's address. Linking also sends the panel's
public key and a signature (it proves the request comes from this panel). IPTV
OS sees the IP address a request comes from, as any website does, and shows it
when you approve the code. IPTV OS never connects to the panel. The card **What
a linked panel sends** lists the same.

### 15.3 Unlinking

**Unlink** (with a confirmation) ends the link here and on iptv-os.com: the
panel's token is revoked and the panel sends nothing more. If iptv-os.com
cannot be reached, the panel is unlinked here anyway; unlink it in your
account too (*Your panels › Unlink*).

A panel unlinked in the account (or by IPTV OS) notices it at its next report
and shows **The panel was unlinked in the account**. Link it again with a new
code at any time.

The link stays with its server: the panel keeps it in its data folder
(`hq-link`), outside its backups. A backup restored on another server is not
linked; link it again there. If the server's `SECRET_KEY` changed, the page says
the link could not be opened: link again and unlink the old entry in your
account.

### 15.4 Paid modules

> The [Marketplace](https://iptv-os.com/marketplace) shows the modules. What can be tried or bought right now is shown by the store page (section 15.5); the following sections describe how the panel handles it.

Paid modules are bought on iptv-os.com (*Modules*), each for one linked panel.
A linked panel asks IPTV OS once a day – and when you click **Report now** –
which modules it may run, and gets back a document signed by IPTV OS for this
panel only. The panel keeps the last one:

- a module runs until its paid end, at most until the document runs out, 14 days
  after it was issued;
- if the panel could not reach IPTV OS for 7 days, it says so;
- after 14 days without a new document every module stops, also after you
  unlinked the panel; a new document switches them on again;
- a module moved to another of your panels runs there from that panel's next
  check; this panel keeps it until its last document runs out.

The document is kept with the link (`hq-link`, outside backups). A panel that
is not linked asks nothing.

### 15.5 The IPTV OS store

The store page shows what IPTV OS offers this panel right now.
The store has its own menu entry, **Settings › IPTV OS
store** (address `/store`, owner only); the linked account card has a button
**IPTV OS store** too.

**Not linked.** The page only explains the store and shows **Link to your
account** (it opens section 15) and **Open Marketplace**. It asks IPTV
OS nothing. If a link waits for its approval, the button says **Continue
linking**.

**Linked.** Each visit asks IPTV OS once which modules it offers this panel.
Names, texts and prices are IPTV OS's, shown as they come; who sees which module
is IPTV OS's choice. Three tiles on top sum it up: **Running on this panel**
(and how many of them are trials), **Waiting for a panel** and **Last check
with IPTV OS** with the date until which the modules are confirmed. Then the page
has three parts:

- **On this panel** – the paid modules this panel runs, as IPTV OS last confirmed
  (the signed document of 15.4): the module, **Active** with "Paid until …" or
  **Trial** with "Free trial until …", and its numbers (e.g. `apps: 5`). A module
  ordered for this panel and not paid yet shows **Awaiting payment** with **Pay on
  iptv-os.com**; one that is paid but not in the panel's document yet shows
  **Refresh needed**.
- **Waiting for a panel** – modules bought in your account that run on no panel.
  **Move to this panel** (with a confirmation) runs one here from now on. Taking a
  module off another panel is done in your account on iptv-os.com.
- **Modules for this panel** – a card per module with its texts, the price per
  month and per year, and its state. **Try free for N days** (N: the module's trial
  length, set by IPTV OS; only where the module has a free trial and it is still open for your account and this panel)
  starts the trial at once, after a confirmation. **Buy on iptv-os.com** opens the
  checkout for this module and this panel in your account on iptv-os.com (sign in
  there if needed); the module runs here once the payment is in and the panel has
  checked again. **Manage on iptv-os.com** opens your modules there. Where a module
  comes in several plans (e.g. Apps for 1, 5 or 30 apps), the plan you bought shows
  **Active** and the others **Other plan runs**; change the plan in your account. A running IPTV OS EPG has
  **Open Streams › EPG**, where you add its countries (chapter [EPG & logos](./epg-and-logos.md)).

**Refresh** sends the report and fetches a new document at once (as **Report
now**). **Open Marketplace** opens the Marketplace preview.

**When IPTV OS cannot be reached** the page says so above the modules:

| Notice | Meaning |
|---|---|
| **IPTV OS not reachable: modules work until …** | The panel could not reach IPTV OS just now. The modules keep running until the date shown (the end of the last document); the panel tries again every hour. |
| **IPTV OS not reached for 7 days: modules stop on …** | No new document for 7 days. Check the server's internet connection and click **Refresh**. |
| **Paid modules are off** | No new document for 14 days: every paid module stopped. The next successful check switches them on again. |

If IPTV OS answered nothing, the page shows what it showed at the last check, or
only **On this panel**.

| Message | What to do |
|---|---|
| The free trial of this module was used already | A trial is given once per account, once per panel and once per e-mail address. Buy the module instead. |
| Confirm your account's e-mail address | Confirm it on iptv-os.com, then try again. |
| This module was moved recently | A module moves once every 14 days. |
| This module runs on another panel | Move it in your account on iptv-os.com. |
| This panel version cannot check modules from IPTV OS yet | The panel has no key to check IPTV OS's documents, so no paid module runs on it; the store still shows what can be bought. |

---

## 16. Who may do what?

| Action | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| View settings | ✓ | ✓ | area **Settings** | ✓ |
| Change settings (bar) | ✓ | ✓ | area **Settings**, write | – |
| Access codes, release channel | ✓ | – | – | – |
| Link to an IPTV OS account, unlink | ✓ | – | – | – |
| IPTV OS store: see it, start a trial, move a module here | ✓ | – | – | – |
| Add, change, delete domains; connect Cloudflare DNS | ✓ | – | – | – |
| Set up e-mail sending | ✓ | – | – | – |
| E-mail templates | ✓ | ✓ | area **Settings**, write | – |
| Notification channels | ✓ | ✓ | – | – |
| Empty a log completely | ✓ | – | – | – |
| **Changed settings**: reset; **Export / import**: import | ✓ | ✓ | area **Settings**, write | – |
| **Logos** section | ✓ | ✓ | area **Channels** | ✓ |
| **Transcoding** section | ✓ | ✓ | area **Channels** | ✓ |

Viewers see most sections read-only. **Integrations**, **Status**, **Data & logs**
and the e-mail templates show them no data. Resellers do not see the settings.

---

## 17. Frequently asked questions

**I changed something but it has no effect.**
Check whether "Save {n} changes" is still shown at the bottom. Only the bar saves
the change. Settings in the **Streaming** section also only apply to viewers who start
a channel afresh.

**How do I change my panel's address?**
The **Panel URL** comes from the server configuration. You add more domains under
**Domains**; to change the address itself, run the installer on the server again
with `--domain`.

**Telegram gets no messages.**
Did you send the bot a message yourself first? Without that it may not write to
you. Check the **Chat ID** and click **Send test**; the row shows the last error.

**My customers get no e-mails.**
Set up sending under **E-mail** and send a **Test e-mail**. If it does not
arrive, check the port and the **Encryption**.

**A MAG box no longer signs in.**
With **Bind each MAC to its first box** on, a new box cannot take over the MAC of
an old one. Give the customer the portal address of their line and check the box
on the line (chapter [Lines](./lines.md)).

**I can't find a setting.**
Type part of its name into "Search settings…" at the top right. The panel opens
the right section and marks the field.

**Where do I set the panel to sign me out after a while?**
Under **Security › Protection**, chapter [Security](./security.md).
