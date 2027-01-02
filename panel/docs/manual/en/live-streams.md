---
description: "Create, start and check live channels in IPTV OS, back them up with spare sources and set up each channel in the channel editor."
---

# Live Streams

A **live stream** (in the panel usually "channel") is a TV channel your server
takes from a source and passes on to your viewers. This chapter shows the
channel list, how you start, stop and check channels, and the channel editor
section by section, with one running example, "Muster Sport 1 HD".

In the menu you find everything under **Streams › Live Streams**.

You rarely create channels by hand; most come from a provider's playlist. How
that works is in the chapter [M3U import & providers](./import-and-providers.md).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Source** | The address the server reads the channel from, usually an entry of a provider's playlist. |
| **Main source / backup** | Row 1 of the sources is the main source, up to 10 more rows are backups. When a source fails, the channel moves on to the next one. |
| **Provider** | A supplier of channels with a limited number of connections (chapter [M3U import & providers](./import-and-providers.md)). |
| **Ingest** | Your server reading the source. |
| **Slug** | The channel's fixed short id in stream addresses, e.g. `muster-sport-1-hd`. |

The short version:

> **A Live channel runs all the time, a channel On demand runs while someone
> watches it, a Stopped one does not run.**

---

## 2. When does a channel run?

Every channel has a **Mode**, the first field of its page:

| Mode | What it does | For |
|---|---|---|
| **Live** | "Runs all the time, also without viewers. Uses one provider connection." The first viewer gets the picture at once. | Your main channels. |
| **On demand** | "Starts with the first viewer." It stops 60 seconds after the last one, so it uses a provider connection only while someone watches. The default for new channels. | All the others. |
| **Stopped** | "Does not run, not even for a viewer." **Live** or **On demand** starts it again. | A channel you want to rest for a while. |

A Live channel comes back by itself after anything that ends it: a source that
fails, a restart or an update of its server. It does not need catch-up. A
channel **with catch-up** (section 5.6) or one **sent to other platforms** is
always Live, because that needs it all the time.

---

## 3. The list

### Summary strip

At the top are counters: **Total**, **Live**, **On demand** (with how many of
them run now), **Stopped**, **Down**, **Problems** and **Disabled**. A click
filters the list, a second click removes the filter. **Viewers** and **Ingest**
(the bitrate of all running channels) sort by viewers or bitrate.

When no stream server is connected, the page says so at the top: no channel
plays then, and the list shows Live channels in red.

### A channel's status

The status is the channel's mode:

| Status | Meaning |
|---|---|
| **Live** | Green while it runs. After it the uptime, if it applies **backup source** (running on a backup right now) and e.g. "3× dropped / 24 h". Grey while it comes up, and outside its hours when it is Live between two times. |
| **On demand** | It waits for its first viewer ("last ran …" or "not watched yet"). |
| **On demand · Live** | On demand, and running now because somebody watches. |
| **Stopped** | Stopped in the panel; after it, since when. It does not start, not even for a viewer, until you press **Start** or **Restart**. |

A channel hidden from every user has **Disabled** beside its mode.

When something is wrong, the mode stays and turns red or yellow with a warning
sign, and the reason stands beside it:

- **Red:** the channel should play and does not. It counts under **Down**: its
  sources fail while someone watches, a Live channel does not run, no server can
  play it, or its provider is disabled. Team members see **Restart** right next
  to it when that can help.
- **Yellow** (**Source problems**), or red with **Source down**: a channel on
  demand whose source had problems in the last checks.

Hover over the status to see why a start failed, per server.

The status comes from the stream servers' reports (every 5 seconds). When a
channel runs on any server, it counts as running. The editor, the filters and the
numbers above the list use the same status. A channel that is down comes with its
reason under the mode; where it is cut short, hover over it or open the channel:

| Reason | Meaning |
|---|---|
| "The source does not work" | The source does not answer or delivers nothing. |
| "Every source failed; the next try comes shortly" | Every source failed several times and is rested for a while (30 minutes, then 60). While someone watches, the server tries the source that is free again soonest every 30 seconds, also while a Live channel runs without one; for a source that refuses for long the pause grows to at most a minute. |
| "Its provider is disabled" | Every source of the channel belongs to a provider you disabled. |
| "It is Live and does not run" | The channel should run all the time, but no server runs it right now. |
| "No server can play it" | None of the channel's servers can take viewers (not connected, draining or agent too old). |
| "The server is full" | The server that should run this Live channel has no room for it. Give the channel another server, add memory to this one, or set fewer channels to **Live**. |
| "Its server's agent is too old (Servers → Update agent)" | A server of the channel is connected, but its agent cannot read this kind of source yet (for example MPEG-DASH), or cannot keep a Live channel running; that one then starts with its first viewer. Update it under **Servers → Update agent**. |

**Viewers** then counts the viewers of all stream servers. The column **Source
server** shows which server reads the channel's source right now. It
appears on wide screens (from 1536 pixels).

### Live pictures

The **Picture** column shows a small still picture of every running channel and
its age, so you see at a glance what is on. Where the list has no room for the
column, the picture stands beside the channel's name in place of the logo; point
at it for its age. Hide the pictures under **Columns › Picture**. The channel editor shows the same picture larger under **Status**.

One of the servers that run the channel makes the picture from what it is
already playing, about every 45 seconds. No provider connection is opened and no
channel is started for it. Pictures take little of a server's time: with many
channels on it, or when it is very busy, they are renewed less often (with 500
channels on two cores about every eight minutes). The panel keeps the newest picture of each channel only and drops it
about five minutes after the channel stopped running.

There is no picture ("No live picture") while a channel is not running, for
adult channels, for channels delivered as **Direct stream** (the servers only pass
their bytes on), for encrypted video, and when FFmpeg is missing on the server.
To turn all pictures off, switch off **Settings › Streaming › Live pictures**.

### Quality problems

The **Quality** column shows icons as soon as a running channel stands out:

| Problem | Meaning |
|---|---|
| **Frozen picture** | The picture has not changed for a while. |
| **No audio** | The source sends no audio, or only silence. |
| **Looping** | The same content repeats instead of the live programme. |
| **Transcoding too slow** | The server converts the channel more slowly than it plays (section 5.6, Transcoding). Choose a lower profile, turn transcoding off for other channels or use a faster server. |
| **Damaged input** | The source delivers damaged data: in 3 or more of the last 60 seconds packets were missing or broken. Viewers see blocks or hear dropouts. The tooltip and the channel editor (**Source data**) say how many packets were missing, dropped as damaged or marked broken by the source, and how often the server had to find its place in the data again. A single hiccup does not show. |
| **Low bitrate** | The source sends less than 200 kbit/s, too little for a picture. Only a hint. |

Frozen picture, no audio, looping, too slow transcoding and damaged input count as **Problems**, together with
channels that are down and sources with problems. For the picture and the sound: check the
source or use another one (section 5.1).

### Filter and search

In the toolbar:

- the mode: **All / Live / On demand / Stopped** (without the disabled channels; the
  counters above filter by state),
- **All categories** or one category,
- **All providers**, **Own sources (no provider)** or one provider,
- **Television and radio**, **Television only** or **Radio only**, once the list
  has a radio station,
- the issue filter: **Any issue**, **Frozen picture**, **No audio**,
  **Looping**, **Damaged input**, **Low bitrate**, **Source failing**, **No EPG**
  or **No server**. **Any issue** finds failing sources, frozen pictures, missing
  sound, loops, damaged input and channels without a server.

The search box finds name, slug, source URL and EPG id; `#123` searches by id.
The `/` key jumps into the search box.

Every filter is part of the page address. A bookmark on "Down" or "No EPG" opens
the list filtered the same way later.

**Views** keeps the filters, the search and the sorting under a name: choose
**Save this view**, and later open it from the same menu. **Manage views** renames
and deletes. Each account has its own views, up to 12 per list, in the browser
where they were saved.

### Adjust the view

- **Columns**: show and hide columns, **Default columns** brings back the
  start. Hidden by default are **EPG**, **Catch-up**, **Auto restart** and
  **Created**.
- **Compact rows** / **Comfortable rows**.
- **Rows per page**: 25 to 500.

Your browser remembers these settings.

### Who is watching?

When the number under **Viewers** is above 0, a click on it opens
"Watching now: …" with the lines that watch the channel. There you can
**Disconnect** single viewers or mark the whole channel with **Fingerprint
channel** (see section 4).

---

## 4. Start, stop and check channels

Every row has its actions on the right:

| Action | What happens |
|---|---|
| **Start** / **Stop** | **Start** starts a Live or a stopped channel; **Stop** ends one and sets its mode to **Stopped**. |
| **Test** | Channels on demand: plays the channel briefly to check its source; afterwards it waits for viewers again. |
| **Restart** | The channel reads its sources again, starting with the main source. Viewers see a short stall. |
| **Preview** | Plays the channel in the browser. |
| **Edit** | Opens the channel editor (section 5). A click on the row does the same. |

The **Actions** menu (three dots) also has:

- **Check source**: the panel opens the source for a few seconds and reports
  video, audio and bitrate, or the error. A running channel is not checked
  ("running right now, no check needed").
- **Replace source from providers…**: opens the search in your providers'
  playlists (section 5.1). The chosen source is saved at once.
- **Fingerprint**: marks the channel. Everyone watching it right now sees
  their own username (or line ID, or a custom text) in the picture for a short
  time. When the channel turns up as a restream somewhere, the name in it shows
  which line leaks it. Details in the chapter [Dashboard & statistics](./dashboard-and-statistics.md),
  section 3.4.
- **Copy slug**, **Copy source URL**.
- **Delete**: the channel disappears for every user. This cannot be undone.

When viewers are watching, the panel asks before **Stop** and **Restart** and
tells you how many. A stopped channel stays stopped: it shows **Stopped** and
does not start again, not for a viewer, a preview or an automatic restart, until
you press **Start** or **Restart**. It stays in your lines' playlists; the
web player says "This channel is stopped." Its
catch-up recording pauses while it is stopped; what was recorded before still
plays, and catch-up viewers are not disconnected. **Stop** is also offered for a
Live channel that is down.

What the buttons do on the stream servers:

| Action | What happens |
|---|---|
| **Start** | The channel starts on its source server (else on the first server that can take viewers). A channel on demand stops again after 60 seconds when nobody watches. |
| **Restart** | Every server the channel runs on reads its sources again, starting with the main source. Viewers stay connected; only when its advanced settings changed since it started do they reconnect. When the channel runs nowhere, it is started. |
| **Stop** | The channel is stopped on every server, its live viewers are disconnected, and it stays **Stopped** as above. |

Only team members see **Start**, **Stop**, **Restart**, **Fingerprint** and
**Copy source URL**. Accounts with read access only see the list without
editing.

### Several channels at once

Tick rows and a bar appears at the bottom. It only offers what changes
something for the selection:

- **Start** (at most 50 at once), **Stop**, **Restart**,
- **Activate**, **Deactivate**,
- **Categories**, **Bouquets**,
- **Servers** (only while the 2.0 stream engine runs, section 5.7),
- under **More**: **Provider**, **Title sync**, **Time offset**, **Auto
  restart**, **Catch-up (TV archive)**, **User agent of the main source**,
  **Referer of the main source**,
- **Delete**.

More bulk changes, for example replacing a source URL in many channels, are
under **Mass Edit** (a chapter of its own).

---

## 5. The channel editor

**New channel** opens an empty editor, a click on a row the existing channel. At
the top is a fixed bar with name, status, slug and ID, the arrows
**Previous channel** / **Next channel** and the buttons **Start** / **Stop**,
**Restart**, **Preview**, **Check** and **Delete**. Below it you jump straight to
a section.

The editor starts with the channel itself: the logo, the **Channel name** and,
right next to it, **Categories** and **Bouquets**; below them **Enabled** and
**More** (section 5.2). Under that the **Sources** are on the left and the
**Servers** at the top of the right column, followed by **Status**, **Logo &
display** and **Info**; EPG, catch-up and **Advanced** follow on the left. On a
narrow screen the right column comes after the sources.

Everything is saved together with **Save** (for new channels **Create**) in the
bar at the bottom, or with `Ctrl`+`S` (Mac: `⌘`+`S`). If you leave the
channel with unsaved changes (menu, Back, **Cancel** or another channel), the
panel asks "Leave without saving?".

### 5.1 Sources

The example: "Muster Sport 1 HD" comes from "Muster Provider", and the same
channel at "Second Provider" is the spare.

1. **Row 1** is the **main source**. Enter the URL or click
   **Pick from providers** (the antenna icon) and search for the channel in
   your providers' playlists.
2. Pick the row's **Provider** on the right. Every row can use another provider;
   the connection counts at that provider.
3. **Add row** or **Providers** adds a **backup**, here the entry from "Second
   Provider". Up to 10 backups are possible, in failover order from top to
   bottom.
4. **Save**.
5. **Scan all**: the panel checks every saved row one after the other and shows
   resolution, video, audio and bitrate, or the error, under **Stream info**.
   **Sort by quality** moves the best working source to the top.

Instead of an address, row 1 can be your **own encoder**: pick
**Own encoder (SRT)** or **Own encoder (RTMP)** under **Source type** and send
the stream from OBS, a hardware encoder or FFmpeg to the stream server. The
chapter [Own encoder](./own-encoder.md) has the steps and the encoder settings.

Allowed are addresses with `http(s)://`, `rtsp(s)://`, `rtmp(s)://`, `srt://`,
`udp://` and `rtp://`. An address the stream servers cannot read is refused on saving,
with the reason. Only saved rows can be scanned; every scan uses a provider
connection for a few seconds.

**What the stream servers read:**

| Source | Example | Note |
|---|---|---|
| MPEG-TS over HTTP(S) | `http://source.example.com/live/123.ts` | The usual case. |
| HLS | `https://source.example.com/live/123.m3u8` | For a master playlist the server takes the variant with the highest bandwidth, or the highest up to **Max. HLS bandwidth** (below). A separate audio track of the playlist is read along, AES-128 is decrypted. The segments may be MPEG-TS, fMP4/CMAF (H.264 or HEVC with AAC, AC-3, E-AC-3 or MP3) or audio-only segments (such as `.aac`). Not read: segments encrypted with SAMPLE-AES or DRM, and other codecs in fMP4; the source then counts as down, with the reason. |
| MPEG-DASH | `https://source.example.com/live/123/manifest.mpd` | Only without encryption. The server takes the video quality with the highest bandwidth, or the highest up to **Max. DASH bandwidth** (below), and the main audio track, and keeps both while the channel runs. The segments are fMP4/CMAF (H.264 or HEVC with AAC, AC-3, E-AC-3 or MP3). Not read: encrypted streams (DRM, ClearKey), WebM and other codecs, subtitles, and live streams that name one file per quality; the source then counts as down, with the reason. The picture is three segments behind the source, or as far as the manifest asks for (at most 30 seconds). When a live stream ends (its manifest says so), the channel plays what is left and goes to its next source; the recording the manifest then names is not played, and the source counts as down until it is live again. A manifest that is a finished recording from the start is played from its beginning to its end; then the channel goes to its next source, and whenever it comes back to the recording (at once when no other source works) it plays it from the beginning again. Cookies and your own request headers go to the host of the address you entered; segments on another host get the user agent and the referer only. Update your stream servers for this (**Servers → Update agent**). |
| UDP, RTP | `udp://239.1.1.1:5000`, `rtp://239.1.1.1:5000` | Multicast or unicast, plain or in RTP with either address. The address must be an IP; `?iface=eth1` picks the network card for multicast. |
| RTSP, RTSPS | `rtsp://camera.example.com/stream` | The first video (H.264 or H.265) and the first audio track. |
| RTMP(S), SRT, files over HTTP(S) | `srt://source.example.com:9000` | Through FFmpeg, only repackaged, never re-encoded. Files end in `.mp4`, `.m4v`, `.mov` or `.flv` and play in real time. |

An HLS row (an address ending in `.m3u8`) has the field **Max. HLS bandwidth**
in kbit/s under its URL: "For an HLS master playlist: the stream servers take
the highest variant at or below this bandwidth (the lowest when every one is
above). Empty: the highest variant." The field moves with its row.

A DASH row (an address ending in `.mpd`) has the field **Max. DASH bandwidth**
in the same place: "For a DASH manifest: the stream servers take the highest
video quality at or below this bandwidth (the lowest when every one is above).
Empty: the highest quality." A scan of such a row shows what the manifest names
(video, audio, resolution and bandwidth of the highest quality) and fetches one
segment. An encrypted stream fails the scan with "The DASH stream is encrypted
(DRM). Encrypted sources are not supported."

Every row has: **Scan**, **Pick from providers**, **Make primary** (the row
becomes the main source, the old main source the first backup), **Remove row**
and arrows to move it.

**How failover works:** when a source stops delivering, the channel moves on to
the next row. While it runs on a backup, the editor says so and the running row
is marked **Active**. The channel goes back to the main source by itself.

In detail: when a source answers "not
found" (404 or 410), the channel moves to the next row at once; on other errors
it tries the same source once more, then the next one. An MPEG-TS source that
delivers nothing for 1.5 seconds while someone watches counts as stalled. Some
providers send several seconds at once and then pause: such a pause is no fault
as long as what came before still plays. For its first data a source has
4 seconds, or 10 when the channel has no other. When a channel starts and its
main source sends nothing for 1.2 seconds, the first backup is opened beside it
and the first picture plays (**Settings › Streaming › Open the backup early**;
only with a free connection at the provider). While
the channel runs on a backup, the server checks the main source every 5 minutes
and switches back as soon as it delivers a picture, without breaking the
running picture. Viewers stay connected through every switch.

A source can also go on sending while its picture stands still or its sound is
gone. After about half a minute the server opens the next source beside it and
changes to it only when that one's picture moves and it has sound. If the
broadcast itself shows a still picture, nothing changes, and the server looks
again after 10 minutes. The main source comes back only when it is well again.
You switch this off under **Settings › Streaming › Change source when the
picture freezes**. It needs a free connection at the provider. Channels that
never had sound do not count as faulty; **Direct Source** has no backups.

The same setting covers a source that delivers damaged data all the time: when
packets were missing or broken in 10 of the last 60 seconds, for another
20 seconds, the server reads the next source beside it for 20 seconds and changes
only when that one had at most half as many seconds with errors. A source that
is as bad or worse never takes over, and the source that was left is not looked
at again for 10 minutes.

A channel that nobody watches stops. When its main source delivered nothing just
before, its next start begins with the backup at once, for 5 minutes after the
failure. **Start** and **Restart** try the main source first in any case.

For that check the server needs a connection of its own at the main source's
provider, beside the one of the running backup. When the provider has none free,
the backup goes on, the server tries again 5 minutes later, and the main source
is the first one tried when the backup ends. **Restart** tries it at once.

**Changing the sources of a running channel:** adding, moving or removing
backups does not interrupt it; the new list counts from the next switch on. A
changed user agent, referer or header does not interrupt it either; it is sent
from the next connection to the source on. When you only remove the row the
channel plays right now, it goes on with the first of the others and viewers see
a short stall. The channel only starts again, and its viewers reconnect, when
that row gets another URL or another **Max. HLS bandwidth**. The editor asks
before it saves such a change.

**A provider you disable** takes its rows out of play: the channel goes on with
the rows of other providers. A channel without one does not start; the list shows
its mode in red with the reason "Its provider is disabled".

Below the table:

| Field | Effect |
|---|---|
| **User agent of the main source** | Sent instead of the provider's user agent. Filled in by the import when the playlist names one. Empty = the provider's. Backups are read with the user agent of their own provider. |
| **Referer of the main source** | For sources that only answer with this referer. Not sent for backups. |

Both belong to the main source. When another row becomes the main source, they
change with it: a source picked from a provider brings what its playlist names.

At the top right is the switch **Keep the name in sync with the provider**: when
the provider renames the channel, the channel name follows. The channel needs a
provider for that. Every change goes into the channel's **Name history**, where
**Restore** brings an old name back (and turns the sync off for that channel).
How often the panel checks the names (hourly by default) you set under
**Settings › Streaming › Title sync**.

### 5.2 Details

#### Mode

**Live**, **On demand** or **Stopped** (section 2). With **Live** you choose
under **When** between **All day** and **Between two times**: every day from
**From** until **Until**, in the panel's time zone (**Settings › General**). The
end may lie after midnight, for example from 18:00 until 02:00. Outside these
hours the channel is on demand.

Good to know about **Live**:

- A Live channel runs all the time, whatever connection limit is set for its
  provider. It counts as used: with **Enforce the connection limit** on, a channel
  on demand of the same provider may find no connection free.
- On a server with many such channels they start one after the other, not all at
  once. A viewer never waits for that.
- **On demand** cannot be chosen while the channel has catch-up or is sent to
  other platforms; the card says so. **Live** cannot be chosen with **Direct
  stream**: there every viewer has a provider connection of their own.
- **Stop** in the list and on the channel's page is the mode **Stopped**;
  **Start** brings back the mode it had.
- Update your stream servers for this (**Servers → Update agent**).
- For many channels at once: **Set mode** in the action bar of the list and
  under **Mass Edit** (chapter [Mass edit & tools](./mass-edit-and-tools.md),
  section 3).

#### The other fields

The block at the top. A click on the logo opens **Choose or upload a logo**.

| Field | Effect |
|---|---|
| **Channel name** | What viewers see in the app. |
| **Categories**, **Bouquets** | Right next to the name (section 5.3). The (i) beside each explains it. |
| **Enabled** | Off = hidden from every user. Shows after the channel is created. |
| **Radio station** | The channel is sound without a picture (section 5.9). |
| **More** | Unfolds "Slug, sort order, notes". Open by itself on a new channel. |
| **Slug (URL id)** | Under **More**. Letters, digits, `-` and `_`. Suggested from the name; cannot be changed after creation. |
| **Type** | Under **More**. **Live** or **Movie (VOD)**. Only when you create the channel. |
| **Sort order** | Under **More**. Lower numbers come first within a category. |
| **Notes** | Under **More**. Internal only, e.g. "check backup on weekends". |

### 5.3 Categories & bouquets

Both stand next to the channel name. A channel can be in several categories;
the starred one is the **primary category**. Under **Bouquets** you choose
bouquets that contain the channel directly. Bouquets with a lock already contain
it through one of its categories; you change that in the bouquet. All about it
in the chapter [Bouquets & Categories](./bouquets-and-categories.md).

### 5.4 EPG

Under **EPG channel ID** you enter the XMLTV id (tvg-id) whose programme the
apps show for this channel. **Search guide channels…** finds it in your EPG
sources, and below you see the programme of the coming hours. **Time offset**
shifts the guide, e.g. by +1:00 h for a +1 channel that uses the guide of the
original.

EPG sources themselves are set up under **Streams › EPG** (chapter
[EPG and Logos](./epg-and-logos.md)).

### 5.5 Logo & display

**Choose or upload a logo**, or enter a **Logo URL**. **Upload your own** takes a
PNG or JPEG of up to 4 MB; the panel keeps it, makes it at most 512 pixels wide
or high, and serves it from your server. The apps show the logo in the channel
list. To give many channels a logo at once, use **Assign logos** in
the list.

### 5.6 Catch-up

**Catch-up (TV archive)** records the channel around the clock, so customers
can watch past programmes from the EPG. Under **Keep recordings for** you choose
**Off** or 1 to 30 days.

Keep in mind:

- Recording runs permanently and keeps a provider connection busy, even when
  nobody watches.
- While the channel runs, the panel estimates the disk space per day.
- When the channel has several servers, only one records it (**Recorded on**).

#### Where catch-up is recorded

The channel's **timeshift server** records it. **Recorded on** says which one
it is:

- "{name}, the timeshift server chosen under the channel's Servers › Advanced." You chose it
  under **Advanced** in the **Servers** card (section 5.7).
- "{name}, chosen automatically: the channel's source server while it can
  record." The panel stays with this server when the load shifts, so the
  recording does not wander.
- In red: "{name} cannot record right now (offline, or its agent is too old): …"
  or "No stream server can record this channel right now: …".

Where the recordings are: in the timeshift server's recording directory, in
pieces of 10 minutes. The install and every agent update create it next to the
server's movie library, on the disk with the most free space:
`/var/lib/iptvos/agent/record`, or `<disk>/iptvos-record` on another disk.
When that disk fills up, the oldest recordings are deleted first. Without a
recording directory (`record.dir`, for example on a server whose agent was not
updated yet) the server does not record, and the panel reports "{channel} is
not being recorded on {server}: …".

What you should know:

- **When the timeshift server changes**, the new server records from then on.
  The old recordings stay on the previous server and are still played from
  there until they expire after the set days. A request goes to the server whose
  recording holds the start of the programme. While that server cannot be
  reached, its period is missing.
- **Older recordings** are deleted by the server in whole pieces once they are
  older than **Keep recordings for**. When you switch catch-up off, the
  recordings so far stay and expire the same way.
- **Gaps**: when more than 3 seconds of the recording are missing (source gone,
  server restarted), there is a gap. Players that know gaps in HLS jump over
  it; others get an error for that piece and then play on. A request that
  starts inside a gap gets an error.
- **Disk**: the server checks it every 10 seconds.

| Used | What happens | Message |
|---|---|---|
| from 85 % | Warning | "The recording disk of {server} is {used} % full ({free} GB free)." |
| from 92 % or less than 5 GB free | The oldest recordings, of any channel, are deleted until there is room again. Imports of films to the same disk wait meanwhile. If deleting frees nothing, because something else fills the disk, it pauses | "… the oldest catch-up is being deleted." |
| from 97 % | Recording stops; it goes on once there is room. Live viewers keep watching. | "The recording disk of {server} is full …: recording has stopped." |

These messages go to your notifications (chapter [Settings](./settings.md)),
each once when the state lasts 30 seconds, and again when it is over. The same
goes for a channel that is not being recorded.

#### Keep a programme

A recording is deleted after the set days. To keep a programme for good, click
**Keep a programme** in the **Catch-up** card: a part of the recording becomes a
title of your library, like an imported file.

1. Under **Programme** choose one the recording holds from start to end, or
   leave **Choose the time yourself** and enter **From** and **To** (at most 12
   hours). Programmes often start late or run over: leave a few minutes before
   and after.
2. Choose the **Library**. Only libraries with the source “URLs” are offered.
3. Check the **Title**; with the **Year** the right details are found on TMDB. In
   a library of series, enter **Season** and **Episode** too.
4. Click **Keep**.

The server that made the recording copies the part and imports it, so it needs a
library and room for the part twice while it works. The title appears once it is
ready; how far it is stands under **Libraries**, in the list of files on the
stream servers, with **from a recording**. Gaps in the recording are missing in the title too:
the minutes stand behind the programme, and a part with more than a tenth missing
cannot be kept. If its start is deleted before the copy is made, the import fails
rather than keep half a programme. Every kept film is a title of its own, even
with the same name. The original recording stays until it expires. If the button is greyed out, the line
below says why. Make sure you may keep the programme and offer it again: a right
to catch-up is often limited to a few days.

#### Plan a recording

**Keep a programme** works on what is recorded already. A programme that has not
begun yet is planned under **Streams → Recordings**: the channel is started and
recorded for that time, also without viewers and also when it has no catch-up,
and the part becomes a title of your library. Afterwards the channel is what it
was before. **Plan a recording** in the channel's **Catch-up** card opens the
same form for that channel.

1. Click **Plan a recording** and choose the **Channel**.
2. Under **Programme** choose one from the channel's guide, or leave **Choose
   the time yourself** and enter **From** and **To** (at most 12 hours together
   with the minutes before and after).
3. **Minutes before** and **Minutes after** are 2 and 10: programmes often start
   early or run over.
4. Choose the **Library** and check the **Title**; in a library of series enter
   **Season** and **Episode** too. They are filled in when the guide names them.
5. **This recording keeps its connection** is off: a viewer's channel comes
   first. When the provider's connections run out, the recording pauses for it,
   and what it misses is missing in the title. Switched on, the recording keeps
   its provider connection, and a viewer's channel does not start until one is
   free.
6. Click **Plan**.

What you should know:

- **The guide moves the programme**: below the times the form says **Follows
  the guide** or **Fixed times**. A plan whose times are those of a programme
  in the guide follows it, up to 6 hours, until the recording begins; while it
  records, a later end is taken over. As soon as you change **From** or **To**
  by hand the plan has fixed times and the guide no longer moves it; choose the
  programme again to follow the guide. Times are moments, so a clock change
  (summer time) shifts nothing.
- **A channel without catch-up** is recorded only for the plan. The server
  deletes that recording again about two hours after the recording's end, and
  viewers get no catch-up from it. A channel with catch-up is recorded anyway; nothing
  changes for it.
- **Where**: the channel's timeshift server records; without one, the panel
  takes a server that runs the channel. That server needs a library for films
  and series and room for the recording and for the title.
- **Two plans on one channel** at the same time share the recording; each title
  is whole.
- **What may go wrong** stands in the form before you save and in the list
  under the plan's status:

| Message | What it means |
|---|---|
| "{server} is not connected. While it is away, nothing is recorded." | The stream server is away. If it comes back during the time, the recording goes on from then. |
| "Update this stream server: the agent on {server} is too old for planned recordings (Servers → Update agent)." | Update the agent before the time; until then the plan does not record. |
| "The disk may not be enough: the recording needs about {need} GB, {free} GB are free." | Estimated from the channel's bitrate, or 8 Mbit/s while it does not run. |
| "The provider allows {n} connections, and more channels of it are to be recorded at this time." | One of them may not get a connection. |
| "The server records {n} channels for plans at this time already, which is the limit." | The plan beyond the limit does not begin. The limit is **Recordings at once per server** at the bottom of the page (10). |
| "The channel is disabled or stopped: it is not recorded while it is." | Enable the channel before the time. |

The list shows **Coming**, **Running**, **Done** and **Failed** recordings,
each with its channel and the server that records it.

- A **Planned** or **Recording** one can be edited (while it records, only its end
  and the **Minutes after**) and cancelled with **Cancel the recording**. A
  cancelled recording keeps nothing.
- **Done**: the title is in the library; its name opens it. When the source
  failed, the server restarted or the recording paused for a viewer, the part is
  missing in the title and the list says "About {n} min are missing in the
  title."
- **Failed**: the line says why, for example "Nothing of this time was recorded."
  A notification goes out: "The planned recording “{title}” on {channel} failed.
  Recordings shows why."; when several fail within ten minutes, one for all:
  "{n} planned recordings failed. Recordings shows why." While the server still
  has the recording (as long as the channel's catch-up, or about two hours
  without), **Try again** makes the title from it.
- A plan that cannot begin (the channel is disabled, the limit is reached) is
  not given up: it stays **Planned**, says why, and begins as soon as it can,
  until its end. It then records what is left.
- When the panel restarts during a recording, the stream server records on and
  the plan goes on where it was. If the panel did not run during the whole
  time, the title is made from what the server has of it: all of it on a
  channel with catch-up. When the stream server restarts, the time it was away
  is missing.
- When the server does not report at the end of a recording, the plan waits
  for it for up to 110 minutes: "Its time is over; waiting for {server} to
  report, which has the recording." Only then it fails.
- If somebody else changed a recording or a rule while you had its form open,
  saving answers "Somebody changed this in the meantime. Reload the list and
  try again."
- Finished, failed and cancelled recordings leave the list after 30 days. The
  titles stay in their library.

**Every episode.** **Record every episode** makes a rule: every programme with
this **Title in the guide** on the channel is recorded.

1. Choose the **Channel** and the **Title in the guide**.
2. Optional: **Days**, and **Starts from** and **Starts until** by the panel's
   clock. A window over midnight belongs to the evening it begins: Monday,
   23:00 to 01:00, takes what starts at 00:30 in the night to Tuesday.
3. **Only new episodes** leaves out repeats the guide marks, and an episode the
   rule has already recorded. When the guide of the channel marks no repeats,
   the form says so.
4. Choose the **Library**. In a library of series the episodes get the guide's
   season and number, or the **Season** of the form and the next free number;
   an episode number the rule already has is left out. In a film library every
   recording is a title of its own, named with the episode's title or its day
   and time.
5. **Keep**: **For ever**, **A number of days** or **The last episodes**. Only
   what this rule records after you set this is deleted by it, and only while
   the title is still in this library as the rule saved it. Everything else
   stays until you delete it yourself: what was recorded before, and what you
   moved, renamed or edited. When you change **Keep** and older episodes would
   fall under it, the form asks "{n} older episodes would be deleted": choose
   **Keep them** or **Delete these {n}**. Every deletion is in the audit log
   with the title.
6. The list **In the next 7 days** shows what the rule takes, and what may go
   wrong with each, before you click **Save**.

The rule reads the guide every minute and plans what it lists for the next 7
days. An episode you cancel stays cancelled, and one you changed by hand stays
as you set it when you change the rule; the rule goes on with the next ones. Deleting the rule removes its recordings that have not begun; what it
recorded stays.

Planned recordings belong to the right **Servers**, like **Keep a programme**.
Resellers and customers cannot plan recordings. Every change is in the audit
log. Make sure you may record the programme and offer it again.

#### Minute Delay

With **Minute Delay** the channel plays live this many minutes behind, from the
recording on its timeshift server, e.g. for viewers in another time zone. The
field appears only when catch-up is on.

1. **Catch-up**: **Keep recordings for** at least 1 day.
2. **Minute Delay**: e.g. `60` min. 0 means off; at most the catch-up days
   times 1440 minus 1.
3. **If the recording is unavailable**:
   - **Play live**: "Viewers get the live picture without the delay, and an alarm
     goes out."
   - **Stop the channel**: "Viewers get no picture until the recording is back,
     and an alarm goes out."
4. **Save**.

Viewers of a delayed channel go only to the timeshift server. The recording
first has to reach back that far: until then, and when nothing reaches the
recording for 30 seconds, the chosen fallback applies. When the timeshift server
cannot be reached, the panel reports "The timeshift server of {channel} cannot
be reached: …", and "{channel} plays with its Minute Delay again." when it is
over.

#### Send to other platforms

A channel can be sent on over RTMP, for example to YouTube, Twitch or a partner's
server. The card **Send to other platforms** stands below **Catch-up**, also for
custom channels.

1. Click **Add platform** and enter a **Name**.
2. **Server URL**: as the platform shows it, without the stream key. It begins
   with `rtmp://` or `rtmps://`.
3. **Stream key**: stored encrypted and not shown again. When you edit a platform,
   leave it empty to keep the current key; a new server URL needs it again.
4. Save. It starts at once if **Enabled** is on.

One of the channel's stream servers sends it: normally the source server, another
one when that is drained or gone for about a minute; never two at once. The list shows from which one, how much has been sent and
how it is doing: **Starting**, **Sending**, **Failed, tried again** with the
reason, or **No server can send it**. After a failure it is tried again, at most a
minute later. When it fails for longer than 30 seconds, a notification goes out,
and another when it has worked again for two minutes.

- A channel that is sent runs all the time and keeps one connection of its provider
  busy.
- The picture is passed unchanged, so it has to be one the platform takes, usually
  H.264. The sound becomes AAC stereo.
- Up to five platforms per channel. **Turn off** in the menu stops one without
  deleting it; a stopped channel is not sent.
- Not for channels with **Direct source** or **Direct stream**: the stream servers
  do not read those.
- The stream servers need the current agent (**Servers → Update agent**).

Send only what you have the rights for: platforms block accounts quickly.

#### Transcoding

Normally your servers pass picture and sound on as they come. With a
**Transcoding profile** (card **Advanced**, **Output**) the server that
reads the source converts the channel. The three built-in profiles make the
picture H.264, at most **1080p**, **720p** or **480p** high, and the sound AAC
stereo; your own profiles (below) make what you set. This helps when

- a source sends HEVC (H.265), 4K, MPEG-2 or a sound format that some of your
  viewers' devices do not play,
- all viewers of a channel have a slow connection and a smaller picture serves
  them better. For some viewers only, use **Lower qualities** (below).

Good to know:

- Transcoding takes **a lot of processor**, unlike everything else the stream
  servers do. Start with one channel, watch it and look at the load on the
  server's page before you turn on more. Only the channel's source server
  converts; the servers below it pass the result on.
- When the server cannot keep up, the channel shows **Transcoding too slow**
  (section 3).
- The channel starts a little later, because its picture has to be converted
  first. The backup is not opened early at the start (**Open the backup
  early**).
- **Looping** is recognised on a converted channel as on any other.
- When the conversion itself fails (the server's memory, a missing encoder, a
  graphics card that went away), that is not a fault of the source: the channel
  does not change to its backup. It goes on as described under "When it does not
  run as the profile says" below.
- A smaller picture is not enlarged. Interlaced pictures become progressive.
  HDR is not converted: its colours look pale.
- A converted channel carries no DVB subtitles and no teletext: what the source
  sends of them is left out, also with **Stream all codecs**. With **Stream all codecs**
  every audio track is converted, otherwise the first.
- Everyone gets the converted channel, also catch-up. A change applies when the
  channel next starts, or at once with **Restart on edit**.
- Not with **Direct source** or **Direct stream**.
- Update your stream servers for this (**Servers → Update agent**); an older
  agent passes the channel on as it is.

**Your own profiles** are under **Settings → Transcoding**. The list shows the
built-in profiles (**Built-in**) and yours, each with its **Output**, its
**Encoder** and the number of channels that use it. **New profile** makes one;
**Copy** in a row's menu starts from an existing one, also from a built-in one,
which cannot be changed itself. Every value is a number or a choice from a list:

| Field | Meaning |
|---|---|
| **Name** | Up to 60 characters; two profiles cannot have the same name. |
| **Picture codec** | **H.264** plays on every player and box. **H.265** gives the same picture at about half the bit rate, but older boxes and browsers cannot play it, and it takes more processor. |
| **Picture size** | **As the source** or at most 2160p to 240p. A smaller source is never enlarged. |
| **Frames per second** | **As the source**, or 24, 25, 30, 50 or 60. |
| **Highest bit rate** | 200 to 50000 kbit/s. The picture never takes more. |
| **Quality** | 16 (the best picture, the most data) to 35; 23 is a good start. Quick Sync and VAAPI cards go by the highest bit rate only. |
| **Keyframe every** | 1 to 10 seconds. A player starts at a keyframe: shorter means a quicker start and a little more data. |
| **Deinterlace** | Interlaced pictures become progressive; others are left alone. When the **Picture size** is not **As the source**, this is always done: an interlaced picture cannot be resized cleanly. |
| **Sound codec** | **AAC** plays everywhere, **MP2** is for old boxes (mono or stereo), **AC-3** for receivers and home cinema. |
| **Sound channels**, **Sound bit rate** | **Mono**, **Stereo** or **5.1**, and a bit rate the codec can make of them. AC-3 in 5.1 takes at least 192 kbit/s. |
| **Even out the loudness** | Quiet passages get louder and loud ones quieter, so channels sound alike. The server looks half a second ahead for it and holds the sound back by about a quarter of a second; picture and sound stay in step, and the first picture comes as quickly as without. |
| **Who converts the picture** | **Automatic**: the server's graphics card if it has one that can make the codec and has a session free, otherwise the processor. **Graphics card**: the same, and the channel says so when it had to take the processor because the server has no card. **Processor**: always the processor. |

**Logo on the picture**: **Upload** takes a PNG (its transparency is kept) or a
JPEG, 16 to 4000 pixels a side and at most 4 MB; the panel writes it anew and
makes large pictures smaller. **Corner**, **Size**, **Distance from the edge**
(both in percent of the picture's width) and **Opacity** place it. The logo is
drawn on every channel of the profile; a radio channel gets none. Channels that
need different logos need a profile each: **Copy** makes one quickly.

**What comes out** at the end of the window says in plain sentences what the
values mean, and how much data a viewer takes an hour at most.

A profile that channels use shows "{n} channels use this profile" with their
names. Saving it restarts only these channels, one after another: they read
their sources again, their viewers stay connected and see a short pause.
**Delete** of a profile in use asks first what its channels get **Instead**:
**No transcoding**, a built-in profile or another one of yours. When somebody
else changed the profile while your window was open, **Save** says so and saves
nothing: reload the page and make your change again.

The **Transcoding profile** of a channel and of **Advanced options** for many
channels (chapter
[Mass edit & tools](./mass-edit-and-tools.md)) offers your profiles below the
built-in ones.

**When it does not run as the profile says**, the channel still plays, and its
**Status** card (row **Transcoding**) and the server's page say who converts it
and why:

| Shown | Meaning |
|---|---|
| **Processor**, **NVIDIA (NVENC)**, **Intel Quick Sync**, **VAAPI** | Who converts the channel now, with its share of the server's processor and the server's name. |
| "The profile asks for a graphics card, but this server has none that can make the codec. The processor converts." | Choose **Automatic**, or give the channel a source server with a card. |
| "Every session of the graphics card is taken. The processor converts." | Some cards' drivers allow only a few encodes at once. The channel goes back to the card when it next starts and a session is free. |
| "The graphics card's encoder failed. The processor converts." | With the last line of the encoder. Look at the card and its driver on the server. One channel that fails leaves the card to the others and stays on the processor for five minutes. When a channel of another profile fails too within two minutes, or the card cannot make its test picture any more, the server leaves the card alone for five minutes. |
| **Not converted**: "The server's transcoding limit is reached. The channel is passed on as its source sends it." | The server converts as many channels as its limits allow (chapter [Servers](./servers.md), section 6.1). Raise the limit, use a graphics card or another source server. A channel that starts is counted with an estimate until the server has measured it. When the conversions take more than the server's share for half a minute, the channel that started last is passed on, one at a time. It is converted again when it next starts and there is room. |
| **Not converted**: "The conversion failed. The channel is passed on as its source sends it." | Neither the card nor the processor could convert it, with the last line of the encoder. The server tries again when the channel next starts. |

#### Lower qualities

A viewer on a weak line sees a picture that stops. With **Lower qualities**
(card **Advanced**, **Output**) his player can go down to a smaller picture and
come back by itself when the line allows it. Nobody has to do anything.

Choose up to three: **720p**, **480p**, **1080p** or your own profiles that make
the picture smaller. The channel as it comes stays the first choice ("Original").
Off for every channel until you choose one.

- It works for viewers who watch over **HLS**: the web player, the channel
  preview and every app that plays the `.m3u8` address and follows its list of
  qualities. Not every app does (see below). **MPEG-TS viewers keep the original**: MPEG-TS has no
  way to change the quality.
- The source is read once, and the original is never converted for this. Each
  lower quality is a conversion of its own on **every server with HLS viewers of
  the channel** and counts against that server's limits (chapter
  [Servers](./servers.md), section 6.1). That costs processor: start with one
  channel and one or two qualities.
- They start with the first viewer over HLS and end about 20 seconds after the
  last one. Nobody waits for them, and changing channels stays as fast as without
  them. **Lower qualities always ready** keeps them as long as the channel runs, also
  without viewers over HLS. It does not keep the channel itself running; that is
  the mode **Live**.
- **A channel in H.264** has them from the first viewer on: until a lower quality is
  there, its place is filled with the original.
- **A channel in HEVC or MPEG-2** cannot fill that place, because the lower qualities
  are H.264. The player that starts the channel therefore gets only the original. It
  finds the lower qualities when it opens the channel again, usually from about ten
  seconds after the channel's start, as does everybody who joins later. With **Lower
  qualities always ready** and the mode **Live** everybody has them. When a
  lower quality ends, its viewers are sent to the original. Some apps do not change
  between two picture codecs by themselves and stay with the original. A device that
  cannot play HEVC shows the lower qualities, but nothing while none of them runs.
- Apps that read with FFmpeg (for example mpv, and many players on boxes) cannot
  change the quality while they play. The server recognises them and gives them only
  the original, so they start as fast as ever.
- Changing the quality shows no jump: picture and sound of all qualities are cut
  at the same places. The sound is the channel's own in every quality.
- From a profile come the size, the highest bit rate, the **Quality** and who
  converts the picture. The codec is always H.264; the profile's sound, frame rate,
  keyframes and logo are not used here.
- A quality that is not smaller than the channel's picture is left out.
- A line counts one connection, whatever quality its player takes.
- Catch-up, a **Minute Delay**, recordings and **Send to other platforms** use the
  original. So does a viewer whose line carries a visible fingerprint. Radio
  channels have no lower qualities. Not with **Direct source** or **Direct stream**.
- A player reads the list of qualities when it opens the channel: who is watching
  when you switch them on gets them the next time. When you switch them off, the
  viewers go on with the original.
- They need room in the server's memory for the HLS segments (`/dev/shm`, usually
  half of the server's memory): three qualities up to 1.7 times what the original
  takes there, on top of it. When the room runs short, the lower qualities go and the
  channels keep theirs.
- Update your stream servers for this (**Servers → Update agent**); an older
  agent offers only the original, and the channel's **Status** card says so.

The **Status** card of a running channel lists under **Lower qualities** each one
with its server, its bit rate, who converts it and its share of the processor; the
server's page has the same in the card **Transcoding**. **Live Connections** shows
next to the channel which lower quality a viewer gets. A quality that is not
offered says why:

| Shown | Meaning |
|---|---|
| "The server's transcoding limit is reached. The channel is offered without this quality." | Raise the limit or choose fewer qualities. Lower qualities go first: a channel that needs its own conversion takes their room. The server tries again every two minutes. |
| "The server makes this quality more slowly than it plays, so the channel is offered without it. …" | Choose a smaller one, or a faster server. |
| "The conversion failed. …" | With the last line of the encoder. |
| "The channel's picture has no complete keyframes …" | The source refreshes its picture bit by bit. Ask the provider for a stream with keyframes, or convert the channel with a **Transcoding profile**; the lower qualities are then made from the converted picture. |
| "The server's memory for the HLS segments has no room left …" | Choose fewer or smaller qualities, or a server with more memory. The server tries again every two minutes. |
| "The channel's own picture is not larger than this quality, so it is not needed." | Nothing to do. |
| "This server's software does not make lower qualities yet and offers only the original. Update the server." | **Servers → Update agent**. |

#### Start buffer

Many players on TVs, boxes and phones do not show a picture until they hold two
or three seconds of the channel. If the server only sends what is live, those
seconds take two or three seconds to arrive. With a **Start buffer** a new
viewer of a running channel begins at a keyframe some seconds back and gets
everything from there in one piece: the player has its seconds at once, shows
the picture and keeps them as a reserve for small hiccups of the connection.

The setting for all channels is under **Settings › Streaming** (**Start
buffer**); a channel's own is in the card **Advanced**, **Output**:

| Choice | Effect |
|---|---|
| **As in Settings › Streaming** | The channel follows the panel's setting. Only in the channel editor. |
| **Automatic** | The default: 3 seconds. Players built on FFmpeg read up to five seconds before they show a picture and get 5 (the user agent names Lavf or mpv). VLC holds one second and starts as with **Off**. |
| **Off** | A viewer starts at the newest keyframe, or at the one before it while the newest is younger than a second. |
| **2**, **3**, **5**, **8 seconds** | This many seconds for every player. |

Good to know:

- The viewer starts at the newest keyframe that is at least that old, so with
  keyframes every 2 seconds and **3 seconds** a viewer gets 3 to 5 seconds. The
  picture then stays that far behind live. A channel whose keyframes are far
  apart is never started more than twice the setting back (5 seconds at
  least); the viewer then starts at the newest keyframe.
- **A channel that is not running** starts as always: the source is opened,
  the backup beside it if the main source sends nothing, and the first
  keyframe goes out as soon as it is there. Nothing waits for the buffer to
  fill; the first viewers of a channel simply get less. In the mode **Live** the
  first viewer gets the seconds too.
- The server keeps these seconds of every running channel in memory, within
  the channel's usual limit. What does not fit is less.
- **HLS:** the first viewer who asks for a running channel as HLS finds the
  first segments ready instead of waiting for one to be written.
- It is for players only. A restreamer's line, a load balancer that takes the
  channel from another server, recordings, **Minute Delay** and a line with a
  visible fingerprint start as before. A viewer who connects twice is as far
  behind the second time as the first.
- A change applies from the next viewer on; the channel is not restarted. Not
  with **Direct stream**, where the server keeps nothing of the channel.
- Update your stream servers for this (**Servers → Update agent**); an older
  agent starts viewers at the newest keyframe.

### 5.7 Servers

Here you choose which stream servers carry the channel and from where each one
gets it (chapter [Servers](./servers.md)). A live channel needs at least one:
a new one shows the card **Servers** with a box per server (on an install with
Main only, Main is ticked) and is not saved without one ("Pick at least one
stream server: a channel without one does not run."); a channel without one
shows "No server: this channel does not run". A saved live channel has the card
**Servers** at the top of the right column: "The source server pulls from the
provider; every server below pulls from the one it hangs under." Custom 24/7
channels do not have it.

At the top of the card you choose **One source server** (default: "One
connection to the provider; the other servers pull from the source server.")
or **Several source servers** ("Every server with viewers connects to the
provider itself: check the provider's connection limit.").

Below that the ticked servers stand as a tree:

- With **One source server** the first one is the source server and has the
  label **Source**. Every other server hangs under it or under another server
  and pulls the channel from that one. The tree goes at most 4 levels deep, the
  source server included.
- With **Several source servers** every ticked server has the label **Source**
  and pulls from the provider itself; there is no nesting. Switching back
  brings the tree back.

Main has the label **Main**, a server that is not connected **Away**, one whose
agent has not enrolled yet **Waiting**. The servers that are not ticked follow
under **Not used**; those that are away or waiting stand greyed under **Away or
waiting**. With no server ticked it says "No server ticked: the channel does not
run. Tick at least one." (chapter [Servers](./servers.md), section 7.)

This is how you put the channel "Muster Sport 1 HD" on three servers, with the
third one getting it through the second:

1. Tick "LB Frankfurt", the second and the third server. A newly ticked server
   hangs under the source server.
2. Drag a server onto another to put it under that one, or between two to
   change the order. The **…** menu of each server does the same with the
   keyboard: **Make source server**, **Move up**, **Move down**, **Pull from
   {name}** (under the server above it) and **Move out from under {name}**.
3. **Save** at the foot of the editor. The servers are saved with the rest of
   the channel; **Discard** also takes back a change in this card.

The order counts: "If the source server is away, the next server in the tree
takes over." Below the tree is one line: "Source now on {name} · Provider
connections: {n}". When the source server's network card is above 90 %, it
adds "The source server's network card is above 90 %." When no ticked server
can be reached, it says "No server in the list is online: the channel does not
start."

When only one server is ticked, every viewer gets the channel from it; the other
servers do not carry the channel then.

Under it the box **Now** shows the plan in force ("Who reads the provider and
who pulls from whom, as the panel planned it a moment ago."): every server that
carries the channel now, each under the server it pulls from. The source server
has the label **The provider**, a server below it names its parent, and one
whose parent cannot be reached has **The provider (its server is not
reachable)**: it reads the provider itself until the panel plans again, so its
viewers go on. The server that records the channel has **Records**.

To change the servers of many live channels at once, use **Servers** in Mass
Edit (chapter [Mass edit & tools](./mass-edit-and-tools.md)).

#### Advanced

Click **Advanced** to unfold the rest. It opens by itself when one of these is
not at its default:

| Field | Effect |
|---|---|
| **Viewer distribution** | **As in Settings › Streaming**, **By free capacity** or **In turn** (chapter [Servers](./servers.md), section 7). |
| **Timeshift server** | Where catch-up is recorded (section 5.6): **Automatic** or a ticked server. |
| **Thumbnail server** | Which server makes the channel's live picture (section 3) while it runs the channel: **Automatic** or a ticked server. If the channel runs on other servers only, one of those makes it. The channel is never started for the picture. |

### 5.8 Status and info

For an existing channel the right column shows:

- **Status**: the live picture (section 3), viewers, uptime, video and audio values, traffic, quality,
  **Dropouts**, why the last start failed on which server, and
  **Watch preview**.
- **Info**: ID (`stream_id`), created, provider and the channel's
  **Playback URLs (XC)**, e.g. `/live/USER/PASS/123.ts`.

> **About the preview:** it does not count as a line connection. If the channel
> is idle it is started and uses one provider connection while you watch. The
> browser cannot play every codec; your viewers' apps still get every track.

**The preview says "This panel runs on HTTPS, but the stream server's play
address is plain HTTP …".** The browser does not load plain HTTP video into an
HTTPS page, so the preview does not try. Click **Set a play domain**: under
**Settings › Streaming**, enter a **Play domain** in the **Play certificate**
card (chapter [Settings](./settings.md), section 6.3). The stream servers then get a
certificate and play over HTTPS. Players and apps are not affected.

### 5.9 Radio stations

A live channel can be an internet radio station. Enter the station's address as
the source, like any other:

- MP3 and AAC streams over HTTP or HTTPS, as Icecast and Shoutcast servers send
  them, also from older servers that answer in their own way, and through
  redirects.
- The address of a `.m3u` or `.pls` file that names the stream.
- HLS with sound only.

The stream server passes the sound on as it is, as MPEG-TS and HLS without a
picture. Titles that a station puts between the sound are taken out. The rules
that judge a picture (**Frozen picture**, waiting for a first picture) do not
apply to a channel without one.

Ogg (Vorbis, Opus), FLAC and WAV cannot be passed on as they are. **Check** says
so for such an address, and the channel does not play.

Turn on **Radio station** in the channel's details so that players know what it
is:

- Apps with an Xtream Codes login get the channel in the live list like every
  other. With **Announce radio stations to apps as radio** under
  **Settings › Playlist & API** (off by default) they get it with the type
  `radio_streams` instead: apps with a radio section show it there, apps without
  one then no longer list it.
- M3U playlists mark it with `radio="true"`.
- The web player shows the station's logo where the picture would be.

When you import a playlist, entries with `radio="true"` or `tvg-type="radio"`
become radio stations by themselves. The title a station is playing is not shown.

---

## 6. Frequently asked questions

**I stopped a channel. Why does it not come back?**
**Stop** keeps a channel stopped until you press **Start** or **Restart**, also
for viewers. Look for **Stopped** in the list.

**A channel's mode is red.**
Hover over the status: the reason is there. Check the source (**Check source**),
replace it (**Replace source from providers…**) or give the channel a backup.

**Channels do not start although the source works.**
Often the provider's connections are all in use. Look on the provider page how
many connections are in use.

**Why is "Scan" greyed out?**
Only saved rows can be scanned. Save first.

**Can I change the slug later?**
No. It is part of every stream address. Create a new channel if you need to.

**My channel stops when nobody watches.**
Its mode is **On demand**: it starts with its first viewer and stops 60 seconds after the last one. Choose the mode **Live** to have it run all the time (section 2).

**Catch-up is on, but there are no recordings.**
Look at what **Recorded on** says under **Catch-up**, and in your notifications
whether "… is not being recorded on …" was reported (section 5.6).

**The channel runs on a backup. How do I get back to the main source?**
At its next start it takes the main source again. You can **Restart** it for
that. The server also checks the main source every 5 minutes and goes back by
itself.
