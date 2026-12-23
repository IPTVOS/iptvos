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
(badge **Provider** or **M3U**). Their own list, with the bulk actions, opens
with the **VOD Streams** button at the top of **Library › Movies**. Custom
channels are under **Streams › Custom Channels**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **VOD stream** | A single movie or episode from a provider playlist, without further info such as plot or rating. |
| **Direct** | The panel relays remote files and counts connections in both modes. The player receives a playback link that hides the provider URL. |
| **Through the server** | Your server fetches the file and passes it on to the player. |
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
- There is **Playback** with **Direct** and **Through the server** (section
  2.3).
- Catch-up and the **Servers** card are missing.

### 2.2 The list

The **VOD Streams** list works like the live stream list. For
VOD there is also:

- the tabs **All / Movies / Series**: **Series** shows the entries whose name
  looks like an episode (e.g. "S01E02"),
- the column **Playback** with **Direct** or **Through the server**,
- in the row menu **Play through the server** or **Use Direct mode**.

There are no filters by server or problem here. A VOD stream is
**Online** while someone plays it, otherwise **Ready** or **Disabled**.

### 2.3 How remote playback works

The panel relays remote files and counts connections in both modes. The player receives a playback link that hides the provider URL.

The **Keep Direct mode for VOD** switch preserves the import setting. Allow panel bandwidth for each viewer. Seeking depends on range support at the provider. Use a public HTTP or HTTPS media file.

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
  detects names such as "S01E02", "S1 E2" or "Season 1 Episode 2" as episodes.
  If there is no series library yet, the panel creates one ("Series"). The
  series land in series categories named like their previous VOD category and
  in the same bouquets.
- The other films go into “Movies (direct)” or “Movies” according to the import setting. The panel
  uses such a library only when it is in no bouquet, and creates one when there
  is none. The titles stay in their categories, so in the same bouquets.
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
   - **Choose logo**: from the logo library (chapter
     [EPG and Logos](./epg-and-logos.md)). Only possible once a name is
     entered.
   - **Categories**: left empty, the channel goes to the category "24/7".
   - **Bouquets**: lines see the channel through these bouquets.
3. Under **Programme**, click **Add titles**, choose a library and search. Add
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
  appears (default: on): the first title starts right away. Off = the position
  in the loop is kept, but the current programme may jump.

You save with **Save**. If the channel is running, it restarts with the new
programme.

### 3.3 Encoding

| Setting | Effect |
|---|---|
| **Auto** (default, recommended) | The files play without conversion if all of them can, otherwise everything is transcoded. |
| **Copy** | The files play without conversion, which costs almost no CPU. Files that devices can't play (e.g. HEVC, 10-bit) are skipped, also in the TV guide. |
| **Transcode** | Every file is converted to H.264 in one fixed size (16:9, 25 fps). Plays any file, but needs CPU while someone watches. |
| **Output resolution** | With **Auto** and **Transcode**: 576p, 720p (default) or 1080p. |
| **Audio language** | Which audio track each file plays, e.g. German. Files without that language play their first track. **First track of each file** always takes the first one. |

Only 8-bit H.264 files play without conversion. The stream servers do not use
**Encoding** and **Audio language** yet (section 3.8).

### 3.4 File check

For an existing channel the panel checks every file automatically: codec,
profile, resolution and audio tracks. The **File check** card counts which
files are OK, which have a note (e.g. different resolution, language missing)
and which are skipped (e.g. no file, unreadable, not playable in **Copy**
mode). **Check again** runs the check once more.

### 3.5 The programme in the TV guide

The panel creates the TV guide from the loop itself. Episodes appear as
"S01E02 · Title", movies as "Title (Year)". The **Schedule (EPG)** card shows
what lines see next in the guide. There is nothing to map.

### 3.6 The list

Under **Streams › Custom Channels** you see per channel the **Status**, what is
on **Now** and **Next**, the **Encoding** and the **Files** (**All files OK**,
notes or skipped files). The tabs filter by status, the search finds channels
or what is on.

Each row has **Preview**, **Fingerprint**, **Channel settings** and the
programme. **Channel settings** opens the normal channel editor: there you
change name, logo, categories and bouquets after creation, switch the channel
off or delete it.

Custom channels are not listed under **Live Streams**.

### 3.7 When a custom channel runs

A custom channel starts when the first viewer tunes in, at the point where the
programme currently is. So whoever tunes in sees the same as in the TV guide.
In the list, a channel without viewers shows **Idle** in grey; that is normal.

### 3.8 On the stream servers

The stream server plays the channel from the files of its VOD library (chapter
[Servers](./servers.md)), in the order of the programme and endlessly:

- A programme entry needs a ready file on the stream servers (chapter
  [Library](./library.md), section 4.6). The server leaves out entries without
  such a file; a channel without any such file does not run there.
- The channel runs on the server that holds most of its files. Files that are only on another server are skipped.
- Nothing is re-encoded while playing. Every file must have the same video codec
  and the same first audio codec as the list's first playable file; the server
  skips another one and gives the reason. **Encoding** and **Audio language** do
  not apply; the first audio track plays.
- The programme in the TV guide still counts with the lengths of the library
  files. When the files on the stream servers are shorter or longer, the channel
  drifts from the guide until its next start.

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

**What does Direct mean for VOD?**
The panel relays remote files and counts connections in both modes. The player receives a playback link that hides the provider URL.

**Can I build a custom channel from VOD streams?**
No. Custom channels only use titles from the **Library**.

**Episodes are missing in my custom channel.**
Look at the **File check**: skipped files don't play. A file also needs a ready
copy on the stream servers and the same codecs as the first file (section 3.8).

**How much CPU does a custom channel need?**
Hardly any. The stream servers play the files without re-encoding (section
3.8).
