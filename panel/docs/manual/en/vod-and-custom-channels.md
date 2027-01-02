---
description: "Movies and episodes from provider playlists as VOD streams in IPTV OS, and your own 24/7 custom channels made from movies and series."
---

# VOD Streams and Custom Channels

**VOD streams** are movies and episodes from your providers' playlists that
customers can play at any time. **Custom channels** are 24/7 channels you put
together yourself from movies and series and that run endlessly like a TV
channel. This chapter covers both, with the examples "Muster-Film" and the
channel "Musterdetektive 24/7".

VOD streams are listed with every other movie under **Library › Movies**
(badge **M3U**). Their own list, with the bulk actions, opens
with the **VOD Streams** button at the top of **Library › Movies**. Custom
channels are under **Streams › Custom Channels**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **VOD stream** | A single movie or episode from a provider playlist, without further info such as plot or rating. |
| **Series library** | Series with seasons and episodes in the **Library** area (BETA). That is where they appear under Series in the apps. |
| **Custom channel** (24/7 channel) | A channel that plays a list of movies and episodes in an endless loop, with a programme created automatically. |

The short version:

> **VOD streams come from the provider. Custom channels you build from your
> library.**

---

## 2. VOD streams

### 2.1 How VOD streams get into the panel

Almost always through the import: in **Import M3U** you set a group's type to
**Movie (VOD)**. Groups with episodes can go straight to the series library
with **Import as series**. All about that in the chapter
[M3U import & providers](./import-and-providers.md).

To create a single VOD stream, use **New VOD stream**. The editor is the same as
for live streams (chapter [Live Streams](./live-streams.md)), with these
differences:

- **Type** is **Movie (VOD)**. The type cannot be changed after creation.
- Catch-up and the **Servers** card are missing.

### 2.2 The list

The **VOD Streams** list works like the live stream list. For
VOD there are also:

- the tabs **All / Movies / Series**: **Series** shows the entries whose name
  looks like an episode (e.g. "S01E02").

There are no filters by server or problem here. A VOD stream is
**Online** while someone plays it, otherwise **Ready** or **Disabled**.

### 2.3 Where they play from

A VOD stream plays through Main: the panel fetches the file with the provider's
user agent and proxy and passes it on. Allow bandwidth on Main for each viewer.
The titles of the library play from the stream servers chosen for them (chapter
[Library](./library.md), section 4.2). The player never sees the provider's
address. Seeking works when the provider answers range requests.

### 2.4 VOD streams become library titles by themselves

VOD streams get no posters, descriptions or ratings. The panel therefore turns
them into library titles by itself, whichever way they came in (playlist or
XUI import, provider, added by hand). There is nothing to click: about a
minute after new VOD streams arrive they appear under **Library › Movies** and
**Library › Series** (BETA, chapter [Library](./library.md)), with posters and
descriptions from TMDB in the content language of their category (chapter
[Bouquets and categories](./bouquets-and-categories.md)).

What happens:

- Episodes go to the series library, sorted by series and season. The panel
  detects names such as "S01E02", "S1 E2", "S01 EP02", "T01E02" or "Season 1
  Episode 2" as episodes, in a series group also "1x02" and "E02" (season 1).
  An entry with several episodes ("S01E01E02", "S01E01-E02") plays for each of
  them. A film that an earlier version made of such an entry becomes its
  episode when you import the group as series again.
  If there is no series library yet, the panel creates one ("Series"). The
  series land in series categories named like their previous VOD category and
  in the same bouquets.
- The other films go into the library "Movies". The panel uses a movie library
  only when it is in no bouquet, and creates one when there is none. The titles
  stay in their categories, so in the same bouquets, and play from the stream
  servers chosen in the import; none chosen = Main.
- The logo is the poster until TMDB's arrives.
- Old links keep working: a player that asks for the old stream number gets the
  film. Favourites and "continue watching" of these films start over in the
  players.
- A film whose link is in the library already joins that title instead of
  becoming a second one; a playlist imported again skips films that are in the
  library.
- The provider line stays with the title (shown when hovering the **M3U**
  badge).
- The VOD streams are deleted once their title is stored.
- Only what a library title keeps whole moves. These stay VOD streams: adult
  and disabled films, films with their own User-Agent or Referer, films in no
  category or in several (a title has one, and lines see it through it), films
  added to a bouquet on their own, films with backup sources. They are still listed and counted under
  **Library › Movies**; the **VOD Streams** button there opens them.

When TMDB finds nothing for a title, the title gets the **Not matched** badge.
The same happens when TMDB only answers with films that fit neither the title
nor the year (one year off is fine).
The menu shows how many there are next to **Movies** and **Series**, and the
list shows a notice with **Show them**. Only these titles need a hand: open one
and pick the right title (chapter [Library](./library.md)).

### 2.5 What the apps see

Apps with an Xtream Codes login list VOD streams under Movies, sorted by their
VOD categories. Each line only sees the VOD streams in its bouquets (chapter
[Bouquets & Categories](./bouquets-and-categories.md)). Only series from the
series library appear under Series.

---

## 3. Custom channels (24/7)

A custom channel plays movies and episodes in a fixed order, endlessly. The
apps show it like a normal live channel, with a programme in the TV guide that
the panel creates itself.

The titles come from the **Library** area (BETA, chapter
[Library](./library.md)), i.e. from movies and series
with files on your stream servers. VOD streams from provider playlists can't be
used.

### 3.1 Creating a channel

The example: a channel "Musterdetektive 24/7" is to show every episode of the
series "Die Musterdetektive".

1. Open **Streams › Custom Channels** and click **New 24/7 channel**.
2. Under **Channel**:
   - **Name**: "Musterdetektive 24/7".
   - **Choose logo**: from the logo library, or a picture of your own (chapter
     [EPG and Logos](./epg-and-logos.md)). Only possible once a name is
     entered.
   - **Categories**: left empty, the channel goes to the category "24/7".
   - **Bouquets**: lines see the channel through these bouquets.
3. Under **Programme**, click **Add titles**, choose a library and search.
   **Show more** at the end of the list loads further titles. Add
   movies one by one with **Add**. For series, open **Episodes** and choose
   **Add all episodes** or a single season.
4. **Create**.

In the example: search "Die Musterdetektive", **Episodes**, **Add all
episodes**.

### 3.2 The programme

The titles play in the order of the list and start over at the end. At the top
you see how many titles there are and how long one loop takes.

- **Move up** / **Move down** move an entry, **Remove** deletes it. For series
  you can remove single episodes.
- **Shuffle** puts the entries in a random order. Episodes of a series stay
  together and in their order.
- When you change the programme of an existing channel, **Start the loop over**
  appears (default: on): the first title starts right away. Off = the title on
  air plays on and the new list follows after it. A title with a fixed time
  still starts on time and ends the title before it.

#### Whole folders, series and categories

**Add titles** has three tabs. **Titles** adds movies and episodes one by one.
The other two add a part of the list that fills itself:

- **Folder**: all titles of a **Watch Folder** of a stream server (chapter
  [Library](./library.md)), or of one **Directory** in it, with or without
  **With the directories below**. A new file joins once its title is in the
  library, a file that is gone is dropped.
- **Category**: all movies and series of a VOD category. A category marked
  **18+** is only for a channel that is in an adult category itself. In any
  other channel, adult titles of a folder, series or category are left out,
  also when they became adult later; the entry says how many.
- **Whole series** (in **Titles**, after **Episodes**): all episodes in their
  order; new episodes join by themselves. **Add all episodes** adds the
  episodes there are now and nothing later.

**Order** is **By name**, **Random** or **Newest first**; a series inside a
category stays together and in its order. The panel compares once a minute.
When the list changes, the title on air is never cut and the TV guide follows.
Such an entry moves and is removed as a whole. A list holds at most 5000
entries; what does not fit is counted at the entry. When you delete the
category or the Watch Folder, its titles stay in the channel and no new ones
join; the question before deleting a category says how many channels follow it.

#### Titles at a fixed time

The clock next to an entry sets its **Fixed time**: **Daily at** or **On weekdays
at** a time of day, in the panel's time zone. The title then starts at that time,
to the minute.

- The other titles fill the time before it, in the order of the list. One that is
  too long for the rest is passed over and has its turn right after.
- When none fits into the rest, the next title is cut off as soon as the fixed
  title starts, and plays again from its beginning later. A title that is longer
  than the time between two fixed times never plays to its end.
- A short title steps in at most once before a fixed time.
- A fixed time also cuts off a title with an earlier one that is still playing.
- A whole season at 20:15 shows one episode each evening. Entries with the same
  time and the same days take turns as well.
- A title that is meant for single days goes before one for every day at the same
  time.

Example: the news daily at 20:00, the detective series on Fridays at 20:15, movies
around them. The TV guide shows the same times.

The channel's stream servers need the current agent for this (**Servers → Update
agent**); until then the panel does not save a fixed time. When you change the
panel's time zone, the times move with it once you save the list again.

You save with **Save**. A running channel goes on with the new programme after
the title on air; with **Start the loop over** it restarts.

### 3.3 Which titles play

The stream servers play the files as they are; nothing is converted while a
channel plays. A title needs a ready copy of its file on the stream server
that plays the channel. What else it needs depends on **Format** in the
**Playback** card:

- **The first title's, leave out the others** (channels from before this
  setting): the file needs the same video codec and the same audio codec as
  the first title that plays. If that is HEVC, only HEVC titles play after it.
- **The most common, prepare the others**, or a format from the list such as
  "H.264 / AAC": a title in another format gets a **prepared copy** in the
  channel's format. Its server makes it once, in the background and one at a
  time, after imports and other conversions, the next titles first. Until it
  is ready the title is left out and shows **Being prepared** with its
  percentage; then it joins by itself. When you change the format or the
  language of a running channel, it goes on as before until as many titles can
  play in the new way, so it never goes off air for it. With **The most
  common** the panel fixes the format once it knows the files, so titles you
  add later never change it.

Below the field you see how many titles get a copy and about how much room
they take on the server, before you save. Picture size, frame rate, bit rate
and the number of audio channels may differ from title to title; no copy is
made for them. A copy is made for another video codec (always to H.264) or
another audio codec (to AAC, AC-3 or E-AC-3). Channels with the same format
share a copy, and it is not a title of your library. Copies take at most a
fifth of the server's disk; the field says how much that is and how much is in
use. When it is full, copies no channel needs any more go first, and a title
whose copy finds no room is left out. HDR films are made into ordinary
pictures, interlaced ones into full frames. The server needs the current agent
(**Servers → Update agent**); with an older one, titles in another format stay
left out.

**Audio language**: the track in this language plays. A title without one
plays its first track and has a note in the list. **Second language** is
carried as a second audio track. A title without it carries its first track
there as well, because a channel's tracks must be the same for every title;
the card says how many titles that is. Forced subtitles are not shown: they
would have to be burnt into the picture of every title.

**Shuffle every round** plays every title once in each round, in another
order. Where two rounds meet a title may come again sooner than that, but at
least a third of the others play in between. The order is the same after a
restart, and the TV guide shows it exactly. Titles with a fixed time keep it.

Titles that do not play are left out of the channel and of the TV guide.

### 3.4 File check

The panel checks the list while you edit it, before you save. A title that does
not play says why right in the list:

| Reason | What to do |
|---|---|
| **No ready copy on a stream server** | Wait until the file is ready, or add one (chapter [Library](./library.md), section 4.6). |
| **The only copy is on another server than the one that plays the channel** | Choose the server that has the files as the channel's source server, or copy the file to this server. |
| **Other codecs than the first title** | Choose a **Format** in the **Playback** card, remove the title, or put titles of one codec into the channel. |
| **Being prepared in the channel's format** | Wait: the title joins when its copy is ready. |
| **The server is still looking at the file; it joins once its codecs are known** | Wait. If it stays, the file is damaged or its server is offline. |
| **No room for its prepared copy on the server** | Choose the format most titles have, take titles out, or give the server a larger disk. |
| **No audio track in the second language – the channel's first track plays there too** | Nothing to do; the title plays. |
| **It has no titles yet** | The folder, series or category is empty. Titles join by themselves. |
| **The copy in the channel's format could not be made; the server tries again** | Look at the server: is its disk full, is the file damaged? |
| **Its codecs cannot be converted to the channel's format** | Choose H.264 as the channel's format, or remove the title. |
| **Another format than the channel's, and the server's agent is too old to prepare a copy** | Update the agent under **Servers → Update agent**. |
| **No video track** | The file has no picture. Remove the title. |

Above the list you see how many titles do not play. The **File check** card
counts the titles that are **OK**, those with a **Note** (e.g. a different
resolution: the picture size switches at this title) and those **Skipped**. You
can save a list with skipped titles; they play as soon as their reason is gone.

### 3.5 The programme in the TV guide

The panel creates the TV guide from the loop itself. Episodes appear as
"S01E02 · Title", movies as "Title (Year)". The **Schedule (EPG)** card shows
what lines see next in the guide. There is nothing to map.

### 3.6 The list

Under **Streams › Custom Channels** you see per channel the **Status**, what is
on **Now** and **Next** and the **Files** (**All files OK**,
notes or skipped files). The status is the channel's mode (section
3.7); the tabs filter by it, the search finds channels
or what is on.

Each row has **Preview**, **Fingerprint**, **Channel settings** and the
programme. **Channel settings** opens the normal channel editor: there you
change **Mode**, name, logo, categories and bouquets after creation, switch the channel
off or delete it.

Custom channels are not listed under **Live Streams**.

### 3.7 When a custom channel runs

Like every live channel, a custom channel has a **Mode** (**Channel settings**;
chapter [Live Streams](./live-streams.md), section 2):

- **On demand**, the default: it starts when the first viewer tunes in, at the
  point where the programme currently is. In the list it shows **On demand** in
  grey while nobody watches; that is normal.
- **Live**: it runs all the time, also without viewers, all day or between two
  times. It uses no provider connection.
- **Stopped**: it does not run, not even for a viewer.

Whoever tunes in sees the same as in the TV guide. For many channels at once, use
**Set mode** under **Mass Edit**.

### 3.8 On the stream servers

The stream server plays the channel from the files of its VOD library (chapter
[Servers](./servers.md)), in the order of the programme and endlessly:

- The channel plays on one server: the source server you chose for it, otherwise
  the one of its servers that holds most of its titles. Titles whose only file is
  on another server are left out (section 3.3); a channel without any playable
  title does not run.
- If that server is away for longer than 30 seconds, another of the channel's
  servers plays the titles it has itself, and the guide shows them. When the server
  has been back for a minute, it plays again.
- The TV guide is made from the same list and the exact lengths of these files,
  so the guide and the picture stay together.
- When a file cannot be played, the channel shows the titles after it instead.
  Once the broken title's time is over, the programme goes on as in the guide.
  Viewers stay connected.

---

## 4. Who may do what?

**VOD streams** belong to the **Channels** area, **custom channels** to the
**Movies & series** area. With read access you see everything; changing things
needs write access. For a custom channel's **Channel settings** you also need
the **Channels** right. Resellers don't see either page.

---

## 5. Frequently asked questions

**My series episodes show up under Movies in the app.**
The panel moves them to the series library by itself about a minute after
they arrive (section 2.4). If they stay under Movies, their names are not
recognised as episodes ("S01E02", "Season 1 Episode 2"), or they have their own
User-Agent or Referer. Import such a group with **Import as series** next time.

**Can I build a custom channel from VOD streams?**
No. Custom channels only use titles from the **Library**.

**Episodes are missing in my custom channel.**
Open the programme: each title that does not play says why (section 3.4).

**How much CPU does a custom channel need?**
Hardly any. The stream servers play the files without re-encoding (section
3.8).
