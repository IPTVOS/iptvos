---
description: "Handle incidents in IPTV OS from the first alert until they are resolved, check restream suspects and set up stream health."
---

# Incidents, restream suspects and stream health

This chapter covers three ways the panel points you to problems:

- **Incidents** collect what goes wrong in operation, from the first alert
  until the problem is over.
- **Restream suspects** lists lines that look like someone re-streams or
  re-sells them.
- **Stream health** decides when a channel counts as unstable.

The running example: the load balancer "LB Frankfurt" fails at night, and the
line `muster-kunde` shows up under **Restream suspects** with 70 points.

In the menu, **Incidents** (BETA) is under **Monitor**; **Restream suspects**
is a tab of that page, next to **Open**, **Resolved** and **Maintenance** (the
old address `/restream` leads there; maintenance windows: chapter [Status page &
maintenance](./status-page.md)). **Stream health** is under **Settings › Streaming**.
All three are for the team only. A team account that may only read the lines
sees **Incidents** with the **Restream suspects** tab alone.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Incident** | A problem with a history: when it started, how often it occurred, who acknowledged it and when it was over. |
| **Acknowledge** | You show your team that someone is on it. The reminders stop. |
| **Resolve** | You close the incident by hand, optionally with a note. |
| **Score** | A line's rating under **Restream suspects**, from 0 to 100. |
| **Mark as fine** | A line is no longer reported as a suspect. |

In short:

> **Incidents open and close by themselves. You acknowledge them so your team
> knows. With restream suspects the panel blocks nothing automatically – you
> decide.**

---

## 2. Incidents

"What went wrong and is going wrong – servers, domains, channels, providers –
from the first alert until it is over. Acknowledge one and the hourly
reminders stop."

### 2.1 First: set up a channel for notifications

If the top says "No channel gets the health alerts yet – incidents are
recorded, but nobody is told.", click **Add a channel**. You land on
**Settings › Notifications** and set up Telegram, e-mail or a webhook there.
Without a channel you only learn about an incident when you look at the panel.

### 2.2 The page

Four tiles are at the top:

| Tile | Meaning |
|---|---|
| **Open now** | Open and acknowledged incidents, below it "{n} critical" |
| **Last 30 days** | Incidents opened in the last 30 days |
| **Time to resolve** | How long it took on average to resolve one, last 30 days |
| **How it works** | **Automatic**: "opened by the alerts, closed when the problem is gone" |

Below are the **Open** and **Resolved** tabs with the columns **State**,
**What**, **Opened** and **Duration**. Under the title is the kind: **Servers
and services** or **Channels**. When a problem occurs several times, the count
is shown (e.g. "3×"). The page reloads every 30 seconds. The number in the menu
counts open and acknowledged incidents.

When no incident is open but the dashboard shows a problem, the **Open** tab lists
it too, with **No open incident** below it. "Nothing open – everything works."
appears only when the dashboard shows no problem either.

A badge shows the state: **Warning**, **Critical** (it pulses as long as
nobody has acknowledged the incident), **Acknowledged** or **Resolved**.

### 2.3 When an incident is opened

The panel opens incidents itself. You cannot create one by hand.

| Source | Examples | It is closed … |
|---|---|---|
| **Servers and services** | CPU, memory or disk above the limit, server unreachable, stream server not answering, errors in EPG or provider playlist (the list from the health banner, chapter [Dashboard & statistics](./dashboard-and-statistics.md)) | when the problem has been gone for two minutes |
| **Provider accounts** | login refused, the provider's line expired, all connections in use, expiring soon | by itself when the alert has not come for a day |
| **Domains** | domain unreachable, certificate expiring | when the domain is reachable again, or after a few hours without a new alert |
| **Channels** | channels down, unstable, frozen, looping | see below |

Problems with servers and services must last a while first: a warning 5
minutes, a critical problem 2 minutes. Short spikes do not become incidents.
When a reported warning gets critical and stays so for 2 minutes, the panel
reports it once more, as critical.

**Channels** depend on the **Channel report** under **Settings ›
Notifications**:

- With the channel report on (default: **Report every** 30 minutes), **one**
  shared incident collects every channel problem. Each report adds the list of
  channels as a note. The incident becomes critical from 10 channels down or 50
  listed. It closes when a report finds nothing.
- With the channel report off, every channel with a problem gets its own
  incident.

A channel counts as down when all its sources rest after failing, or after three
failures in a row without a picture in between. With the report off you get one
alert for that and one all-clear when it plays again, when a check of its source
works, or when it is not to run any more: you stop, disable or delete it, or
disable the provider of all its sources. A channel that plays on a backup or on
another server is not down. If nobody watches the channel any more, its outage
closes after 24 hours without a message.

**Problems before a channel is listed** sets how many problems a channel needs
before it is in the report (default 5).

### 2.4 Working on an incident

Clicking a row opens the incident. At the top are the number, kind and start,
with the buttons on the right:

- **Acknowledge**: only while the incident is open. Your name then appears in
  the **Details**.
- **Resolve**: closes the incident. Whatever is in the note box is saved as the
  closing note.

The **Timeline** card shows everything that happened: **Opened**, **Escalated
to critical**, **Acknowledged**, **Note**, **Reminder sent**, **Resolved** or
**Resolved by itself**. Below it you write a note ("What was checked, what was
done …", at most 4,000 characters) and save it with **Add note**.

The **Details** show the **Duration**, **Last seen** with the number of
repeats, who acknowledged and who resolved it ("by itself (the problem is
gone)"). **Open the page** goes to the affected page in the panel. While the
incident is open it also says "Customers affected? Tell them on the status
page".

**Reminders** only exist for critical incidents nobody has acknowledged yet:
about once an hour through your notification channels. As soon as someone
clicks **Acknowledge**, they stop.

> **Caution:** Only resolve an incident by hand when the problem is really
> fixed. If a server problem goes on, the panel opens no new incident for it
> until it has been gone once and comes back. Most of the time you do not need
> **Resolve** at all: incidents close by themselves.

Resolved incidents stay visible for a year. The **Resolved** tab shows the
last 200.

### Example: "LB Frankfurt" fails

1. At night the load balancer "LB Frankfurt" stops reporting. After two
   minutes the panel opens a critical incident and sends the alert to your
   notification channels.
2. In the morning your admin clicks **Acknowledge**. The hourly reminders stop.
3. They restart the server and write the note "Server restarted at the
   hoster".
4. As soon as "LB Frankfurt" is reachable again, the **Timeline** says
   "Resolved by itself". The **Duration** shows how long the outage lasted.

---

## 3. Restream suspects

"Lines that look like someone re-streams or re-sells them. Nothing is blocked
automatically."

### 3.1 How the score is made

Every hour the panel rates each line used in the last day. It only looks at
its own database and opens no connection. The basis is every address and
player of the line in the last 24 hours, and what the line played on the last
three days.

The main rule: a connection plays one thing at a time, a channel, a movie or
an episode. Someone watching switches, a restream holds one stream day and
night. So a line that plays the same thing around the clock is reported by
this alone.

| Reason | Points | When |
|---|---|---|
| **One stream around the clock** | +60 | The same channel, movie or episode played 20 hours or more on 2 of the last 3 days (today counts). The detail shows the stream and its longest day. |
| **Copies the library** | +40 | A hint: in the last 24 hours the line fetched 20 or more movies or episodes nearly whole, at least 24 hours of film, in less than half the time its connections need to play them. The detail reads, for example, "Fetched 41 titles, 63 h of film, in 5 h". |
| **Server address** | +40 | At least one address belongs to a data centre or hoster. |
| **Streaming tool as player** | +30 | The player reports itself as a tool, e.g. FFmpeg, curl, wget, Streamlink or a restream program. |
| **FFmpeg-based player** | +10 | The player starts with `Lavf/` (only when no tool was found). |
| **Plays around the clock** | +20 | 20 hours or more of playing on 2 of the last 3 days, with switching: channels, movies and episodes all count (only when the line did not hold one stream). |
| **Many addresses (24 h)** | +15 | 5 or more addresses |
| **Several countries** | +10 | 2 or more countries |

The score never goes above 100.

**Copies the library** rests on a second rule: what a line's connections can
show in an hour is an hour of film each. The panel counts how much of every movie
and episode a line was sent, on the stream servers and on Main, and keeps the
count for a day. It is a hint, not a finding: with 40 points the line is listed,
and the team is notified only when another sign comes with it, for example a
server address or a streaming tool as player.

- A title counts once 32 MiB of it went out, and as fetched nearly whole when
  80 % of its file went out and 52 of the file's 64 equal parts were touched. A
  part read many times counts once. A box that loads the beginning of many films
  for its previews, a player that repeats a scene and a viewer who looks into a
  film leave no trace.
- The time runs from the start of the first of these titles to the end of the
  last, and is at least an hour. The line's connections are its **Max
  connections**; for a line without a limit it is the number of titles it was
  really fetching at the same time.
- Below 20 titles and 24 hours of film nothing is said: a child that goes through
  thirty episodes in an afternoon with a player that loads whole files, a season
  saved in an app for a journey, a family on four connections, a series marathon
  and watching at double speed stay below the rule. So does a bar or a hotel on a
  line without a limit whose rooms each watch their own films.
- Lines of the restream kind are not counted.

What the rule does not find:

- a copy of fewer than 20 titles or less than 24 hours of film in a day;
- a copy no faster than twice watching speed on each of the line's connections;
- on a line without a limit, a copy that fetches many titles at the same time
  (it looks like as many viewers);
- titles whose length the panel does not know, a provider's titles that play as
  HLS, and of your own files the HLS form and the version for older players;
- what a stream server sends that is not updated yet.

With **Delivery speed of movies and episodes** set (chapter
[Settings](./settings.md), section 6.1) a copy of your own files takes far longer,
and the rule still finds it: the slowest speed you can choose is three times the
bitrate.

- From **30 points** a line is listed, in amber.
- From **60 points** it is red and the team gets a notification ("{n} line(s)
  look like a restream: …"). The panel reports a line again only when its
  score has risen by at least 10.

A restream suspect does not become an incident. Lines of the restream kind,
which you sell expressly for re-streaming, are not rated (chapter
[Packages](./packages.md)). When a line drops below 30 points, it leaves the
list on the next run.

**Check now** starts the rating at once. The panel then reports how many lines
it checked. After the panel restarts, the first automatic rating runs one hour
later.

### 3.2 The list

The columns are **Line** (with status, connections and owner below it),
**Score**, **Why** (each reason with points and a detail, e.g. the player or
the countries) and **Checked**. On the right are **Fingerprint** and a menu:

| Action | Effect |
|---|---|
| **Fingerprint** | For a line you already suspect: choose which of its channels, then the channel's fingerprint window opens with only this line chosen (chapter [Dashboard & statistics](./dashboard-and-statistics.md), section 3.4). If its username turns up on someone else's service, you have the source. |
| **Mark as fine** | "Marked as fine – not reported again". The line leaves the list. |
| **Watch again** | Undoes the marking. |
| **Disable line** | Asks first and disables the line. Its viewers are stopped. |

You see marked lines again with the **Show lines marked as fine** switch.

> **Tip:** A score is a hint, not proof. A hotel or a company network can have
> a server address, and some smart TV players use FFmpeg. Only a fingerprint
> makes you sure.

### 3.3 Restream whitelist

At the bottom of the page is the **Settings** card with **Restream whitelist**:
"How many server IPs / networks a restream line may list (customer area and
panel)." This only concerns lines of the restream kind, not the list above.
1 to 1,000 entries are allowed, default 100.

### Example: `muster-kunde` with 70 points

The list shows `muster-kunde` in red with 70 points:

- **Server address** +40 (a data centre),
- **Plays around the clock** +20,
- **FFmpeg-based player** +10 (`Lavf/…`).

1. **Fingerprint** on the channel the line is watching. To check everyone on
   that channel at once, use **Fingerprint channel** instead (chapter
   [Dashboard & statistics](./dashboard-and-statistics.md), section 3.4).
2. If `muster-kunde` shows up in the picture of someone else's service:
   **Disable line**.
3. If it turns out the customer runs a server of their own for a hotel and
   this was agreed: **Mark as fine**. For customers like that, a restream
   package is the better fit.

---

## 4. Stream health

Under **Settings › Streaming** is the **Stream health** card: "Watches the
channels: running ones count as working, failed starts are counted. Neither
uses an extra connection."

| Field | Default | Meaning |
|---|---|---|
| **Unstable after … failures** | 10 | "Failures (restarts) within the time window; you get a notification." |
| **Time window** | last 6 h | 1 to 48 hours |
| **Check duration** | 15 s | How long **Check source** may take at most. A provider connection is in use for that long. |
| **Check channels nobody watches** | Off | After how long without a sign of life a channel is checked, see below |

The panel opens no source on its own as long as **Check channels nobody
watches** is off: it only evaluates what is running anyway. You check a single
channel with **Check source** (chapter [Live Streams](./live-streams.md)).

### Check channels nobody watches

Channels start when a viewer opens them. One that nobody has opened for days may
have stopped working without anyone noticing. With this setting the panel starts
a channel that has neither played nor been checked for the chosen time (6 hours
to 7 days) on its stream server, as for a viewer, and stops it once it plays or
all its sources have failed. That takes a few seconds, at most 40.

- A channel without a working source shows **Source down** in the list of live
  streams, as after **Check source**; one that works stays **Waiting**. The reason
  is in the channel's start history.
- A provider is only used while it has at least two connections free, one for
  the check and one for a viewer who comes meanwhile. A provider with one
  connection is never checked.
- A check that gets no connection, or that the provider turns away because of
  too many requests, says nothing about the channel. It is tried again after an
  hour at the earliest.
- At most four channels are checked at a time and one per provider. With many
  channels a round takes hours: 1,000 channels of one provider take about two
  hours or more.
- **Direct stream** and custom channels are left out.
- Channels that stopped working come in one notification, at most every six
  hours; during a long round after about an hour, with what was found by then. A check raises no alarm and opens no incident for a single channel.

### What the panel detects

| Shown as | Meaning | Notification |
|---|---|---|
| **Not working** | 3 failed starts in a row, or every source failed | yes, critical, once per outage |
| **Unstable** | As many failures in the time window as set in **Unstable after … failures** | yes, at most once per time window |
| **Frozen picture** | The picture has not changed for 10 seconds, or no new picture for 8 seconds while the sound goes on | yes, at most once an hour |
| **Looping ({n}×)** | The timestamps jump, or the same pictures come again in the same order | from 3 loops in 10 minutes |
| **No audio** | The channel has no sound track, its sound stopped for 10 seconds, or it sends only silence | no |
| **Damaged input** | The source's data had missing or broken packets in 3 or more of the last 60 seconds | no |
| **Low bitrate** | A channel with a picture below 200 kbit/s | no |

The panel only detects **Frozen picture**, **Looping**, **No audio** and **Low
bitrate** on channels that are running. The stream servers check every
running channel all the time; they do not decode the picture or the sound,
they compare the data of the frames.

**Frozen picture** also covers a source that sends a still image as normal
video, a black picture and a test card. A channel that shows a still image on
purpose (radio with a picture) is reported frozen too.

**No audio** also covers silence, but only for AAC sound. Silence in MP2 or
AC-3 sound cannot be told from the data.

**Looping** finds a recording played again without being re-encoded, and a
source whose timestamps start again. A recording that is re-encoded on every
pass is not detected. A pre-made clip aired again unchanged within 10 minutes
(an ident, a commercial) counts as one loop too; the notification only comes
from 3 loops.

A channel that is frozen or has no sound for 3 minutes is listed on the status
page (section 9 of chapter [Tickets & problem reports](./tickets-and-reports.md)).

Section 2.3 explains how these alerts become incidents.

---

## 5. Who may do what?

| Page | Owner, admin | Staff | Viewer |
|---|---|---|---|
| **Incidents** | everything | area **Servers**: read = list, write = **Acknowledge**, **Resolve**, notes, **Post the update** (only for incidents the panel opened itself) and the **Maintenance** tab | view only |
| **Restream suspects** | everything | area **Lines & packages**: read = list, write = **Check now**, actions, **Fingerprint** | view only |
| **Stream health** | everything | area **Settings** | view only |

The **Restream whitelist** card saves into the settings. Staff also need write
access to **Settings** for it.

Over the API, write access to the area **Requests & reports** allows public
updates for every incident. The area **Servers** allows them only for incidents
the panel opened itself, not for those your support team opened.

---

## 6. Frequently asked questions

**Do I have to resolve every incident by hand?**
No. Incidents close as soon as the problem is gone. **Acknowledge** is enough
for your team to know someone is on it.

**Why do I get no message about an incident?**
Check that a channel is set up under **Settings › Notifications** and gets the
health alerts. Reminders only exist for critical incidents nobody has
acknowledged.

**Does the panel block restreamers automatically?**
No. It lists suspects and notifies from 60 points. Disabling is up to you.

**A line is a restream suspect but is a normal customer.**
**Mark as fine** stops the panel reporting it. **Watch again** takes that back.

**A channel shows "No audio" but I get no message.**
The panel sends no notification for **No audio** and **Low bitrate**. You see
them on the dashboard and in the **Live Streams** list.
