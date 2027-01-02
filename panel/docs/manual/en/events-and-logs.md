---
description: "Follow what goes wrong with channels and stream servers in IPTV OS: events, alert thresholds, logs in the panel, the support bundle and each viewer's connection quality."
---

# Events, alert thresholds, logs and the support bundle

This chapter covers five things that help you find the cause of a problem
without signing in to a server:

- **Events** lists what goes wrong with all channels and stream servers.
- **Alert thresholds** decide when such a problem becomes a message.
- **Logs** shows the last log lines of the panel and of each stream server.
- **Support bundle** is one file for support, without secrets.
- **Quality** in **Live Connections** says how well each viewer's connection
  keeps up.

The running example: the provider "Muster 1" fails in the evening, and 40 of its
channels go down within a minute.

In the menu, **Events** is under **Streams**. **Logs** and **Support bundle**
are tabs of **Maintenance** (under **Settings**). Who sees what: section 7.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Event** | One problem of a channel or a stream server: what, where, since when, how often. |
| **Open** | The problem still lasts. |
| **Alert threshold** | A limit you set. Beyond it, the panel sends a message to your notification channels. |
| **Quiet hours** | Times in which the thresholds send nothing. |
| **Placeholder** | What stands in the support bundle where a name or an address stood, for example `line-3fa2b1c9`. |

In short:

> **Events are a list you read. Messages come from the thresholds, and all but one are off until you switch them on.**

---

## 2. Events

**Streams › Events** has three tabs: **Now**, **All events** and **Alert
thresholds**.

**Now** shows only what is open, with the count next to the tab. **All events**
shows everything that was there in the chosen time: what is still open stands
first, however long ago it began, then the rest, the newest first. Four tiles
above the table count the rows: **Problems now** (or **Events**), **Critical**,
**Warning** and **Info**.

| Column | Content |
|---|---|
| **Event** | The kind, in the colour of its severity; a dot marks an open one. Next to it "7×" if it happened seven times, and below it the cause as the server reported it. |
| **Channel** | The channel; a click opens it. "–" for an event of a server. |
| **Server** | The stream server; a click opens its page. |
| **Provider** | The channel's provider; a click shows only this provider's events. |
| **First** | When the problem started |
| **State** | "Open for 17 min" or "Ended 2 hr. ago" |

The kinds:

| Kind | Meaning | Severity |
|---|---|---|
| **Source down** | The channel plays on this server from none of its sources. | Critical |
| **On backup source** | The channel plays from a backup source. The row ends when it is back on the first one. | Warning |
| **No picture** | The source delivers, but the picture stands still. | Warning |
| **No sound** | The source has no sound track that plays. | Warning |
| **Silence** | The sound track is there, but silent. | Warning |
| **Damaged source** | The source delivers faulty data. | Warning |
| **Source restarted** | The server connected to the source again. | Info |
| **Conversion too slow** | Transcoding does not keep up with the channel. | Warning |
| **Server away** | A stream server is not connected to the panel. | Critical |
| **Recording failed** | A recording or the catch-up recording could not be written. | Critical |
| **Push failed** | Sending a channel to another platform failed. | Warning |
| **Import failed** | A movie or an episode could not be imported. | Warning |

Above the table you filter by **Kind**, **Severity**, server and provider, and,
under **All events**, by time (**Last hour**, **Last 24 hours**, **Last 7 days**,
**Last 14 days**; what is open is in every one of them). The search finds channel, server, provider and the text of
the cause. Filters are part of the page's address. The table shows the newest
200 rows; narrow the time or the filters to see older ones.

### One row per problem

A problem is one row, however long it lasts. A problem that ends and comes back
within 15 minutes counts up its row instead of adding a new one: a channel whose
source drops every minute for an hour is one row with "31×", not 60 rows.

Only started channels are followed. A channel that nobody watches and that is
not kept running has no events.

### How long events are kept

14 days; you change this under **Settings › Data & logs**, row **Events** (1 to
90 days). Independently of the days the panel keeps at most 500,000 rows and
deletes the oldest ended ones beyond that.

### Example: the provider fails

Under **Now** 40 rows **Source down** appear. You click "Muster 1" in the
**Provider** column: only its rows stay, and **Every server** shows that they
are on every server, so the cause is the provider, not a server of yours.

---

## 3. Alert thresholds

The tab **Alert thresholds** holds nine thresholds. After the update the panel
sends what it sent before, the alerts of **Settings › Notifications**, and eight
thresholds are off. **A network does not arrive** is on: it replaces the earlier
message that starts from a network failed. A threshold you switch on adds its
own alert.

| Threshold | Sends when | Default |
|---|---|---|
| **Channel down** | a started channel plays on no server for this long | 5 minutes |
| **Many channels of one provider down** | this many channels of one provider are down at once. You get one message for the provider, not one per channel. It lasts until fewer than half of this number are down. | 10 channels, for 2 minutes |
| **Provider connections nearly used up** | a provider with a connection limit uses this share of it | 90 percent, for 5 minutes |
| **Processor load** | a server's processor is this busy | 90 percent, for 10 minutes |
| **Memory** | a server's memory is this full | 90 percent, for 10 minutes |
| **Disk** | a server's fullest disk is this full | 90 percent, for 5 minutes |
| **Traffic** | a server's network card is this busy, measured against its speed | 90 percent, for 10 minutes |
| **Certificate running out** | a certificate a stream server serves is valid for no more than this many days | 14 days |
| **A network does not arrive** | **Monitor › Reach** finds that the viewers of a network no longer arrive at a server while others do (chapter [Servers](./servers.md), section 11) | as set under **Settings › Streaming › Reach watch** |

Each threshold has a switch, its number, where it applies **For minutes**, and
**Sent to**. Leave **Sent to** empty to send it to every notification channel
that takes this kind of alert: "Channel failures" for the two channel
thresholds, "Server problems" for the others. Or choose the channels that get
it. A threshold sends nothing while no enabled notification channel takes its
kind; the page says so.

The card **Sending** applies to the thresholds of this page only:

| Setting | Effect |
|---|---|
| **Quiet hours** | Between **From** and **Until** no alert of these thresholds is sent. What is still wrong when they end is sent then, and so is the message that an earlier alert is over. The times are in the panel's time zone. |
| **Hold critical alerts too** | Off: **Channel down** and **Many channels of one provider down** are sent at any time. |
| **Message when it is over** | One message when the problem of an alert has ended (see below). |
| **Not again within (minutes)** | The same alert is not sent again within this time, also when the problem ended and came back. Default 60. |

Every alert of a threshold is also an incident under **Monitor › Incidents**
(chapter [Incidents & restream](./incidents-and-restream.md)); it closes by
itself when the problem is over. When you switch a threshold off, its open
incidents close without a message. A critical incident that nobody acknowledges
is sent again every hour: to the channels of **Sent to**, and not in the
**Quiet hours** when **Hold critical alerts too** is on.

### When an alert is over

A problem is over when it has stayed away for as long as it had to last before
the alert, at most five minutes. A short dip ends nothing. A renewed
certificate is over at once.

The message says what the panel knows:

- A channel "plays again" when a server shows it playing. When its server
  stopped it because nobody watches it any more, the message says that it is no
  longer started.
- The message for a provider says how many of its channels are still down. Until
  then its channels send nothing of their own.
- While a stream server does not report, nobody knows how its channels do:
  their alerts stay open until it reports again or you remove it. The alerts of
  channels on other servers go on as usual.
- A network "reaches" the server "again" when its lines arrived for five minutes.
  When nobody of it was sent there for an hour, the message says that it is not
  known.
- When what an alert was about is gone (a channel, a server, a provider's
  limit), the incident closes without a message.

A restart of the panel changes none of this: open alerts stay open, are not sent
again, and end as described.

**Save** applies the changes within half a minute.

### Example: one message instead of forty

You switch on **Channel down** (5 minutes) and **Many channels of one provider
down** (10 channels). When "Muster 1" fails, you get one message after two
minutes: "Provider Muster 1: 40 channels are down at once." The 40 channels
send no message of their own. When they play again: "Provider Muster 1: the
outage is over. Channels still down: 0."

---

## 4. Logs

**Maintenance › Logs** shows the last log lines of the panel and of each stream
server, without access to the server. Choose the source (**Panel** or a
server), the level (**Every level**, **Info and above**, **Warnings and
errors**, **Errors only**) and a text to search for. The page refreshes by
itself; the button next to "Live" pauses that.

Each source keeps its newest 2,000 lines in memory, and the page shows the
newest 500 that match. The lines start again when the panel or the server's
agent restarts: for older lines you still need the server's own log. A server
that is "not connected" or "needs an update" has no lines here.

Before a line is kept, the panel and the agents remove from it: passwords,
tokens and keys, the access data in a source's address (the host stays), what
stands in a player's or a portal's address (user name, password, token),
everything after a `?`, e-mail addresses and the addresses of set-top boxes.
`[removed]` stands in their place. A very long line is cut and ends with "…". Names of lines and accounts and network addresses are shown only to the
roles in section 7.

---

## 5. Support bundle

**Maintenance › Support bundle** makes one ZIP file for support. Only the owner
can make it.

1. Click **Make bundle**.
2. The card **The bundle** lists every file. Click a file to read it exactly as
   it is in the ZIP.
3. Click **Download**. The bundle is ready for 15 minutes; after that, make it
   again.

**What is in it:** the versions of the panel, the database and each stream
server's agent; the settings that are switches and numbers; each stream
server's state and load; the last 500 events with the names of channels,
servers and providers; the last 500 log lines of the panel and of each
connected stream server; the database's migration level and how many lines,
channels and providers exist.

**What is not in it:** passwords, tokens, keys and certificates; customers'
names and e-mail addresses, and the names of the panel's accounts; lines' user
names and passwords and the access data of providers and sources; network
addresses and host names, the panel's own, the viewers' and the sources' (only
the names of public services stay; `README.txt` in the bundle lists them);
settings that hold a name, an address, a path or a text (they read
`[not included]`).

Where a name, access data or an address stood, a placeholder stands, such as
`line-3fa2b1c9`, `ip-5c01d2aa` or `host-77b0c3e1`: the same one for the same value, so support
can follow one line through the file without knowing who it is. The
placeholders of another panel are different. Names and passwords that are common
words or short numbers, such as `admin` or `8080`, are replaced only where they
stand as access data. What somebody typed into a free text the panel cannot
know: read the files before you hand them on.

The panel sends the bundle nowhere: you download it and decide who gets it.
Making and downloading a bundle are recorded in the **Audit Log**.

---

## 6. Connection quality of a viewer

**Monitor › Live Connections** has the column **Quality** for live channels:

| Verdict | Meaning |
|---|---|
| **Good** | The connection keeps up with the channel. |
| **Fair** | It falls behind now and then: the server skipped ahead once in the last minute, it reads 6 seconds or more further behind live than where it began, takes less than 93 % of the data the channel sends, or asked for 2 or more HLS segments late in the last minute. |
| **Poor** | It does not keep up: the server skipped ahead at least twice in the last minute, it reads 15 seconds or more further behind live than where it began, it takes less than 80 % of the data the channel sends, or it left out 3 or more HLS segments in the last minute. |

The reason stands below the verdict in words, for example "Reads 8 s behind
live". "–" means not judged: the first half minute of a connection, a paused
player and the first seconds after it goes on, a channel with **Direct stream**,
a movie or a recording. To see one line only, click its username, or open **Live
Connections** from the line.

"Where it began" takes the channel's **Start buffer** into account: a viewer that
gets its first 5 seconds at once stays 5 seconds behind live, and nothing is
wrong with that. After a pause it counts from where the player went on.

The verdict comes from what the stream server sees of the connection; it does
not measure the viewer's device. The card **Connection quality** above the
table sums it up **By server** and by the viewers' network, and says in one
sentence where the cause likely is: at a server, in one network, or at single
viewers. A server or a network is marked **Many poor** when at least 5 of its
viewers are judged and a third of them or more are poor.

A stream server whose agent is older reports nothing the verdict needs; its
viewers stay "–" until the server is updated.

---

## 7. Who may do what?

| Role | Events | Alert thresholds | Logs | Support bundle | Quality |
|---|---|---|---|---|---|
| **Owner** | sees | changes | sees, with names and network addresses | makes and downloads | sees |
| **Admin** | sees | changes | sees, with names and network addresses | – | sees |
| **Viewer** | sees | reads | sees, with names, without network addresses | – | sees |
| **Staff** | with the area **Channels** or **Servers** | reads with the area **Settings**, changes with write access to it | with the area **Servers**; names only with **Lines & packages**, network addresses only with **Live connections** | – | with the area **Live connections** |
| **Reseller** | – | – | – | – | the verdict on the connections of their own lines |

A staff account that sees **Events** through **Servers** alone gets the
channels' names without a link.

---

## 8. Frequently asked questions

**A channel was down and has no event.** Only started channels are followed. A
channel nobody watched at that time did not run, so nothing could fail.

**I switched on a threshold and get nothing.** Check that an enabled channel
under **Settings › Notifications** takes "Channel failures" or "Server
problems", that you are not in the **Quiet hours**, and that the same alert was
not already sent within **Not again within (minutes)**.

**Do the thresholds replace the alerts I already get?** No, with one exception:
**A network does not arrive** replaces the message that starts from a network
failed. The others come in addition; what was sent before the update is sent as
before.

**The log of a server is empty.** Its agent restarted a moment ago, or the
server is not connected.

**Can support see my customers in the bundle?** No. Read the files in the card
**The bundle** before you download: what you see there is what the ZIP holds.
