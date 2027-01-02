---
description: "Read the IPTV OS dashboard, see who is watching what under Live Connections, and follow viewers, bandwidth and sales over time."
---

# Dashboard, live connections and statistics

Three pages show you how your panel is doing right now and how the last few
days went:

- The **Dashboard** shows the state at a glance.
- **Live Connections** shows who is watching what.
- **Statistics** shows viewers, bandwidth and sales over time.

The running example: in the evening the dashboard reports a problem, and the
line `muster-kunde` has been watching the channel "Muster Kino HD" for hours
from a server address.

In the menu all three pages are under **Monitor**. Resellers have a dashboard
and a **Live Connections** list of their own (section 6), but no
**Statistics**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Health banner** | The bar at the top of the dashboard: green "Everything is working", otherwise amber or red with the list of problems. |
| **Tile** | A box with a number, e.g. **Viewers now**. A click opens the matching page. |
| **Connection** | A player that is currently getting a channel, movie or episode through a line. |
| **Disconnect** | Ends a connection at once. The line stays active. |
| **Fingerprint** | Marks a channel: for a short time everyone watching it sees their own username in the picture. |

In short:

> **The dashboard tells you that something is going on, the live connections
> tell you who is watching, and the statistics show you the history.**

---

## 2. The dashboard

At the top it says "Live state of your IPTV platform." and on the right the
**Server time**. Your browser shows that time in its own time zone, so it
differs if your server is in another time zone.

When a check for updates found a new version, a notice appears above it. The
panel does not check by itself. Updates are installed
under **Maintenance › Updates** (chapter
[Backups & updates](./backups-and-updates.md)).

### 2.1 The health banner

The banner checks the stream servers (chapter [Servers](./servers.md)) and the
panel's own server. It reloads every 5 seconds. When nothing is wrong it says
"Everything is working" with "Servers up: {n} · channels running: {c}".
Otherwise it shows "{n} problems need attention", amber for warnings only, red
when at least one problem is critical. Each problem has an **Open** link to the
matching page; for the play certificate that is **Settings › Streaming**:

| Problem | Level |
|---|---|
| "{server} is away: no report from it" | critical |
| "The stream agent on the panel's own server ({server}) is not connected: …" | warning |
| "Channels down, their source does not work ({n}): {names}" | critical |
| "Channels down, every source failed and the next try comes shortly ({n}): {names}" | critical |
| "Channels without a server that can play them ({n}): {names}" | critical |
| "{server}: disk {pct} % full" (from 85 %) | warning |
| "{server}: disk full ({pct} %), recording and imports stopped" (from 97 %) | critical |
| "The play certificate ends in {n} days" | under 30 days a warning, under 21 days critical |
| "No play certificate: getting one failed" | critical |
| "Servers on an older agent, update them: {n}" | warning |
| "{server}: high network usage ({n} % of its network card)" (from 95 % of its **Network card speed**; the server still takes new viewers) | warning |
| "{server}: processor busy ({n} %)", "{server}: memory almost full ({n} %)" (from 90 %, when it does not drop below 80 % for ten minutes) | warning |

For channels that are down the dashboard names three at most. The checks of the
panel's own server, the EPG sources and the providers are listed too. These
limits apply to the panel's server:

| What | Warning from | Critical from |
|---|---|---|
| CPU | 85 % | 95 % |
| Memory | 90 % | 97 % |
| Disk | 85 % | 95 % |

An EPG source or a provider playlist that cannot be loaded gives a warning.

The panel also opens the **Incidents** from the problems in the banner
(chapter [Incidents & restream](./incidents-and-restream.md)); high network
usage is a warning on the dashboard only, without an incident.

### 2.2 The last 24 hours, and what waits for you

- **Last 24 hours**: the most viewers at once with the average, and the peak
  bandwidth with the data sent, each with its course over the day. The
  percentage compares with the 24 hours before; it appears once two full days
  were counted. **Statistics** opens the page with the charts.
- **Waiting for you**: provider accounts that have expired, expire within 7 days
  or use all their connections, orders waiting for their payment, open tickets
  and reports, lines due for renewal, and requests for movies and series. Each
  entry opens its page. You see only what your account may open, and the card
  is gone when nothing waits.

### 2.3 The tiles

Most numbers reload every 5 to 15 seconds. The first five come from the
stream servers' reports:

| Tile | Number | Below it |
|---|---|---|
| **Servers** | Stream servers up / all | "All up", "Away: {n}" or "{n} waiting" |
| **Channels running** | Channels running on any server | "{starting} starting · {down} down" |
| **Viewers now** | Viewers on all stream servers | "on the stream servers" |
| **Traffic out** | What all servers send | "In …"; "Needs updated agents" when an agent does not report the numbers yet |
| **Certificate** | Days until the play certificate expires; a click opens **Settings › Streaming** | "left on the play certificate" or "No play domain set up" |
| **Lines** | All lines | How many are active and how many expired |
| **Channels** | All streams, VOD streams and disabled ones included | The split live / VOD |
| **Movies** / **Series** | Titles in your libraries | "in the library (VOD OS) – VOD streams are not counted" |
| **Requests** | Open requests for movies and series | "waiting" |
| **EPG** | Share of live channels with a guide | "{n} of {total} live channels" |
| **Providers** | Number of providers | "{used} / {max} connections in use"; ∞ when an enabled provider has no limit |

Below the first tiles is the **Servers** table: "Live numbers from each
server's last report. Open one to see what runs on it." Columns: **Name**,
**State** (with **Older agent** when it should be updated), **Viewers**,
**In**, **Out**, **Disk** and **Agent**. A click opens the server's page.
Servers still waiting for enrollment are one line below it ("1 server is
waiting for enrollment").

### 2.4 The cards below

- **Most watched streams**: the top 10 of the **Last 7 days**, with the tabs
  **Live**, **Custom Channels** and VOD (the last two only when there are
  any). **View all** opens **Statistics**.
- **Recently added**: the twelve newest movies and episodes of the library. The
  card only appears when there are any.

### Example: the banner turns amber

1. The banner turns amber and shows a warning about the main server's CPU
   load.
2. **Open** goes to the **Servers** page (chapter [Servers](./servers.md)).
3. The **Viewers now** tile tells you whether the load comes from many viewers.
   **Live Connections** shows who they are.

---

## 3. Live connections

"Who is watching what, right now." At the top right it says "Live · updated
{n} s ago": the page reloads every 5 seconds. The button next to it pauses the
refresh (the list then stays as it is, "Paused") and starts it again.

Four tiles sum up the moment: **Viewers** (live, and movies and episodes),
**Lines watching** (how many of them on more than one connection),
**Channels and titles** (with the most watched) and **Countries** (with the one
with the most viewers). Previews in the panel do not count.

### 3.1 The map

The **Viewers by country** map shows the viewers of every server by country
(GeoIP). **World** shows the whole map, **Viewers** only the countries where
someone watches. Next to it are the **Top countries**. Clicking a country
filters the table to it. You clear the filter with the × next to the country.

Live and VOD viewers both count. Connections without a known country and
previews in the panel are left out of the map.

Next to the map, **Most watched** lists the eight channels or titles,
**Server**s or **Networks** (internet providers) with the most viewers, each
with its share as a bar. Selecting a row shows only its viewers in the table.

### 3.2 The table

Above the table are the count ("{n} viewers"), the choice **All**, **Live**,
**Movies** and **Series** (only while someone watches VOD), the grouping
(**List**, **By line**, **By channel**, **By server**) and the search. The search
finds username, channel, IP address, provider and server. A click on a username
shows only that line's connections. Every filter appears as a button with ×
next to the grouping; **Clear filters** removes them all. Filters and grouping
are part of the page's address, so a filtered view can be bookmarked or sent.

| Column | Content |
|---|---|
| **Line** | The username. "marked" appears next to it when the line currently sees a fingerprint. |
| **Watching** | The channel, or **Movie** / **Episode** with the title. For the team a click on the channel opens "Watching now: {name}". A size next to the channel, for example **480p**: the player gets this lower quality now (chapter [Live Streams](./live-streams.md), section 5.6, Lower qualities). |
| **Server** | The load balancer the connection runs through, or **Main** |
| **IP address** | Flag, address and the internet provider below |
| **Client** | The player (user agent). The tooltip shows the full text. |
| **Since** | How long the connection has been open |
| **Quality** | **Good**, **Fair** or **Poor** with the reason below, for live channels: how well the connection keeps up (chapter [Events, alert thresholds, logs](./events-and-logs.md), section 6) |
| **Data sent** | What the server has sent to this connection so far. Below it, **jumps**: how often the viewer's connection was too slow, so that the picture jumped ahead (MPEG-TS only) |

The newest connections are at the top, 50 per page; the pager offers 25, 50,
100 and 250. **Disconnect** is the icon at the end of each row.

The groupings show one row per line, channel or server: its viewers (with the
share as a bar), how many IP addresses and countries, and the data sent.
**By line** puts a line watched on many addresses in plain view. A click on a
row shows its connections.

The list comes from the stream servers' reports (every 5 seconds). **Server** shows the connection's stream server. Older agents report
no data sent and no client.

### 3.3 Disconnect

**Disconnect** ends a connection. The panel asks first ("Disconnect {user}
from {channel}?") and reports "Viewer disconnected."

The server ends the connection at once, and it leaves the list for 15 seconds.

> **Important:** **Disconnect** blocks nothing. The line stays active and the
> player can connect again at once. If a line really should stop watching,
> disable it (chapter [Lines](./lines.md)).

### 3.4 Fingerprint

A fingerprint is put on a channel, not on a single viewer: everyone watching
the channel sees their own username burned into the picture. When the channel
turns up on someone else's service, the name in it tells you which line it is
passed on through.

In the table, click the channel under **Watching**. "Watching now: {name}"
opens with everyone watching it; **Fingerprint channel** at the bottom opens
the **Fingerprint channel: {name}** window. You reach the same window from
**Channels** (section 4 of the chapter [Live streams](./live-streams.md)).

1. The window starts with the whole channel: "All {n} lines watching now". The
   line below shows how many encoders run for this, for about 30 seconds.
   **Choose lines** opens the list if you want to leave some lines out.
2. **Text**: **Username** (default), **Line ID** or **Custom** (at most 60
   characters, the same for every line, so it only shows that the channel was
   marked, not who leaks it).
3. **Text size** and **Text visible for** (3 to 7 seconds).
4. **Mark all {n}** (**Mark {n}** once you have changed the list).

Each marked line sees its text in the picture of this channel for about 30
seconds; its other channels are not affected. At most 20 encoders run at once;
with more viewers the rest follow in waves. **Stop** cancels it, including the
waves still waiting.

### Example: checking `muster-kunde`

1. Search for `muster-kunde`. The row shows "Muster Kino HD", the client
   `Lavf/…` and a data centre as the internet provider.
2. Click the channel under **Watching**, then **Fingerprint channel**,
   **Text**: **Username**, **Mark all {n}**. Everyone watching the channel
   sees their own name.
3. If you then see `muster-kunde` in the picture of someone else's service,
   disable the line. The panel reports suspicions like this itself under
   **Restream suspects** (chapter [Incidents & restream](./incidents-and-restream.md)).

---

## 4. Statistics

"Viewers, bandwidth and sales over time. Sampled every minute, stored every 5
minutes." At the top you choose the range: **24 h**, **7 days**, **30 days** or
**90 days**. The longer the range, the coarser the points: 5 minutes, 1 hour, 6
hours, 1 day. How long the values are kept is set under **Settings › Data &
logs** (default: 400 days).

If it says **No data yet**, the panel has only just started collecting. The
first values appear after 5 minutes.

### 4.1 Tiles

| Tile | Meaning |
|---|---|
| **Peak viewers** | The highest number of viewers at once in the range, with the time |
| **Average viewers** | The average; below it "peak {n} lines at once" |
| **Peak bandwidth** | The highest outgoing bandwidth of all servers together |
| **Data sent** | What every server sent in the range, in GB or TB |

The viewer numbers in **Statistics** count every running connection, like
**Viewers now** on the dashboard: live channels, custom channels (24/7), movies
and episodes. Your own previews in the panel do not count.

### 4.2 Charts

- **Viewers**: "Highest value per interval: connections on channels, movies
  and episodes, and lines watching." A line watching a channel and a movie
  counts twice under **Viewers (connections)** and once under **Lines**.
- **Outgoing bandwidth (Mbit/s)**: "Average per interval, stacked by server."
  The **Main server** comes first. For the main server this is all outgoing
  traffic of the machine, not only the streams.
- **New lines**: every line created on a day, trial lines included.
- **Credits spent**: "Credits resellers spent per day on new and extended
  lines." Refunds are subtracted.

**New lines** and **Credits spent** always show at least 7 days, even in the
**24 h** range.

The values come from the stream servers' reports, which the panel samples every
5 seconds and sums up per minute. In **Outgoing bandwidth** the panel's server
shows all its traffic, every other stream server appears under its name with
what its agent reports.

### 4.3 Most watched

The ranking at the bottom shows what is watched:

1. Choose the kind: **Live**, **24/7**, **Movies** or **Series**.
2. **Most watched** or **Least watched**. For movies and series also **By
   plays** or **By watch time**.
3. Period: the last 7, 30 or 90 days.

The columns are **Watch time**, **Peak**, **Starts** or **Plays**,
**Viewers** (distinct lines) and **Per day**.

**Least watched** also lists entries nobody watched.

---

## 5. Who may do what?

| Page | Owner, admin | Staff | Viewer |
|---|---|---|---|
| **Dashboard** | everything | always visible; some tiles need read access to their area (e.g. **Channels** for EPG and providers) | sees everything |
| **Live Connections** | everything | area **Live connections**: read = list, write = **Disconnect**; **Fingerprint channel** needs write access to **Channels** | view only |
| **Statistics** | everything | always readable | view only |

---

## 6. For resellers

A reseller's dashboard looks different: at the top it says "Welcome back,
{name}" with the **New line** button. The tiles:

- **Credits**: the account's balance.
- **Active lines**: with the total, expired lines and trial lines.
- **Viewers now**.
- **Sub-Resellers** when the account may create them, otherwise **Expiring
  within 7 days**.

Below are the cards **Expiring within 7 days** ("Extend these lines before
your customers lose access.") and **Recent connections**.

Under **Live Connections** a reseller sees the connections of their lines and
of the lines of all accounts below them, with the map and **Disconnect**, but without
**Fingerprint**. More in the chapter [The reseller panel](./reseller-panel.md).

---

## 7. Frequently asked questions

**Why does "Viewers now" show a different number than the statistics?**
Both count the same connections. **Viewers now** is this moment,
**Statistics** samples every minute and shows the highest value per interval.
Values recorded before the update that added movies and episodes contain
channels only.

**I disconnected a line and it is back straight away.**
**Disconnect** only ends the running connection. Disable the line or change
its password if it should no longer watch.

**The Live Connections list is empty although viewers are there.**
When the stream server cannot be reached, the page also says "Nobody is
watching right now." Check the health banner on the dashboard for a reported
problem.

**Why does "Server time" show the wrong time?**
The time is shown in your browser's time zone. The panel counts the daily
values in **Statistics** in its own time zone (**Settings › General**).

**How long are the statistics kept?**
400 days by default, adjustable under **Settings › Data & logs**. The
rankings go back up to 90 days.
