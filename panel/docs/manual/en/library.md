---
description: "Your own movies and series in IPTV OS (BETA): libraries on your servers, Movies and Series, requests."
---

# Library: movies and series (BETA)

The **Library** is your own collection of movies and series. The files sit on
your stream servers. The panel matches them to titles, fetches posters and
descriptions and shows them in the apps under Movies and Series. You bring the
files yourself: the panel does not search for or download titles.

This chapter covers setup and day-to-day work. The running example is a movie
library "Movies EN" with the movie "The Sample Case" and a series library with
the series "The Sample Detectives".

> **BETA:** Every menu item under **Library** carries the **Beta** badge
> ("works, not fully proven yet"). Try new settings on a few titles first.

Movies and episodes from provider playlists are **not** part of the library.
They are VOD streams and are covered in the chapter
[VOD & custom channels](./vod-and-custom-channels.md).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Library** | Movies **or** series in one language, e.g. "Movies EN". Its titles are links (URLs), also to files on your stream servers. |
| **Request** | A title wish from a line or a reseller that you approve or decline. |
| **TMDB** | The Movie Database: supplies titles, posters, descriptions and episode lists. |

In short:

> **Your file → import on a stream server → library → apps.**

---

## 2. What you need

The library is built on three parts. The page **Library › VOD OS** checks
them for you (section 3). Set them up in this order:

| Step | Where | What for |
|---|---|---|
| 1. TMDB key | **Settings › Integrations** (chapter [Settings](./settings.md)) | Posters and descriptions |
| 2. Stream servers | **Monitor › Servers** (chapter [Servers](./servers.md)) and the card **Files on the stream servers** on the **Libraries** page (section 4.6) | Disk space and delivery of the files |
| 3. Library | **Library › Libraries** (section 4) | Which titles belong to which library, categories in the apps |

---

## 3. VOD OS: the overview

**Library › VOD OS** shows movies and series together: whether everything is
set up, what the libraries hold and what could be better. The page refreshes
every 30 seconds.

### 3.1 The setup checklist

At the top it says **Everything is set up** or **{n} things need attention**.
Below is one tile per part. If there is a problem, **Set up** takes you to the
right page.

| Tile | Red when … | Yellow when … |
|---|---|---|
| **Metadata (TMDB)** | no TMDB key is saved | – |
| **Libraries** | there is no library yet | an enabled library has no folder on a server |
| **Disk space** | a disk is 95% full | a disk is 85% full |

### 3.2 Numbers and suggestions

The tiles below count **Movies**, **Series**, **Episodes**, the size and the
open **Requests**. A click opens the matching page. There is also a chart
**Added in the last 30 days** and the split by **Quality**.

The **Suggestions** card says what could be better, for example:

- movies have more than one file,
- files are not matched to a title,
- a library is scanned too often.

Each suggestion has **Open**.

---

## 4. Libraries

**Library › Libraries** shows a card per library with the
number of titles and links. At the bottom is the card **Files on the stream
servers** (section 4.6).

### 4.1 Creating a library

The example: the movie library "Movies EN".

1. Click **Add library**.
2. **Name**: "Movies EN".
3. **Type**: **Movies** or **Series**. The type cannot be changed later, so
   you need two libraries for movies and series.
4. **Metadata language**: the panel fetches titles and descriptions from TMDB
   in this language. A movie or series category can have its own **Content
   language** (chapter [Bouquets and categories](./bouquets-and-categories.md));
   its titles then come in that language.
5. **Prefix**: goes in front of the categories in the apps, e.g. EN →
   "EN | Action". It follows the language; you can change it.
6. **Bouquets**: lines with one of these bouquets see the library (section
   4.3).
7. The category settings (section 4.4) can stay as they are for now.
8. Leave **Enabled** on and save.

Every new library is a library of links (URLs).

### 4.2 Libraries with URLs

Every movie and episode of a library is a link. The links come from a
playlist import, a move from another panel, the API or the files imported on
the stream servers (section 4.6). There is no form to enter links by hand.

Under **Playback** you choose:

- **Direct (legacy)** — The panel relays remote files and counts connections in both modes. The player receives a playback link that hides the provider URL.
- **Through the panel**: the panel fetches the link and passes it on to the
  player. This is needed for sources that only accept the panel's address.

### 4.3 Which lines see a library

The same rule applies as for channels (chapter
[Bouquets & Categories](./bouquets-and-categories.md)):

- A line **without** bouquets sees every enabled library.
- A line **with** bouquets sees only the libraries in those bouquets.

If a library is in no bouquet, the card warns: "In no bouquet: lines with
bouquets do not see this library – only lines without any." **Make a bouquet
for it** or **Add to a bouquet** fixes that.

Switching **Enabled** off hides the library from all apps.

### 4.4 Categories in the apps

Under **Categories in the apps** you decide how the apps sort the titles. The
ready-made presets:

| Preset | Result |
|---|---|
| **Streaming style** (default) | genres and rows on top, like streaming services |
| **Simple genres** | genres only |
| **By year** | categories by year ranges |
| **One list** | a single category with every title |

Or set it yourself: **By genre**, **By year**, **Genre + year** or **One
list**, plus **Genres per title**, **Smallest genre** (smaller genres get no
category of their own) and **Year ranges**. Under **Rows on top (a title can
be in several)** you switch on extra categories: **Recently added** (last 14
days), **New this year**, **Top rated** (TMDB rating 7.5 or more), **4K UHD**,
**Family & kids**, **Documentaries** and **Classics**.

The panel creates these categories itself and keeps them up to date. You
cannot delete them. **How the players show it** shows what the result looks
like in the apps (section 7).

### 4.5 Deleting a library

Titles and file index disappear from the panel. The files on the servers stay.

### 4.6 Files on the stream servers

The card **Files on the stream servers** at the bottom of the **Libraries**
page: "Files imported on the stream servers. A file becomes a title of its
library once it is ready; players see nothing before." It only appears while
the 2.0 stream engine runs on your panel (chapter [Servers](./servers.md)).

#### How it works

- Every file has a **home server**: the server with a VOD library that imports
  and keeps it. Every server gets its library when it is installed or with its
  next agent update, on the disk with the most free space.
- The import checks the file and, when needed, converts it once: in the end it
  is an MP4 file. Video in H.264 or HEVC and sound in AAC, MP3, AC-3 or E-AC-3
  stay as they are; everything else is converted once (video to H.264, sound to
  AAC). The resolution stays.
- When it is ready it goes to a **mirror**, a second server, and becomes a
  title in a library with the source "URLs" (section 4.2).
  Its details come from TMDB.
- Viewers play the movie from a stream server; other servers fetch it from the
  home server or mirror the first time it is asked for and keep a copy.

The top of the card says "Home servers: {homes}. Caches: {caches}." with the
free space of each home server. Notes appear when something is missing, for
example:

- "{server} has no VOD library yet. It gets one with its next agent update."
- "The VOD disk of {server} is almost full ({free} free). New files go to
  servers with more room."
- "FFmpeg is missing on {server}, so its imports wait. Updating its agent
  installs it."
- "No library with the source “URLs” yet. Add one under Libraries: the titles go
  there." (section 4.1)

#### Importing a file

1. **Import file**.
2. **Library**: a library with the source "URLs" for movies or series. Series
   files need the season and episode in their name, e.g.
   `Sample Show S01E02.mkv`.
3. **Home server**: **Automatic** (the server with a VOD library that has the
   most free space) or a particular server.
4. **Source**:
   - **From a URL**: http or https; the home server downloads the file.
   - **A file on the server (Watch Folder)**: an absolute path inside one of
     the server's Watch Folders. The install and every agent update give each
     server two, next to its library: `…/watch/movies` for movies and
     `…/watch/series` for series, i.e. `/var/lib/iptvos/agent/vod/watch/movies`,
     or `<disk>/iptvos-vod/watch/movies` when the library is on another disk.
   - **Upload from this computer**: the file goes to the panel first, the home
     server fetches it from there; the panel's copy is removed afterwards. The
     field names the limit: "Up to {limit} per file."
5. **Import**. It says "Import queued."

A file larger than the limit, or one there is no room for on the home server
(about twice the file) or, for an upload, on the panel, is refused before it is
sent, with the reason.

#### The list

| Column | Content |
|---|---|
| **Title** | Title or file name, below it where it came from: **from a URL**, **from the server**, **uploaded** or **Watch Folder** |
| **State** | See below; below it the step ("Step: …") or the error |
| **Server** | The home server, "Away, last seen {time}" when it cannot be reached, and "Mirror: {names}" |
| **Size**, **Added** | |

| State | Meaning |
|---|---|
| **Queued** | Waiting for the import, or being downloaded. |
| **Importing** | The home server checks and prepares the file. |
| **Ready** | Playable and a title of its library. |
| **Failed** | The reason is below, e.g. "The file is larger than the limit for imports." or "The server has no room for this file." |
| **Duplicate** | The same file exists already; it is not imported again. |
| **Moving** | The file moves to another server (see "Moving to another server"). |
| **Deleting** | The file is being deleted on its home server. |

The **File actions** menu:

- **Import again** (when **Failed**),
- **Move to another server…** and **Stop moving** (see "Moving to another server" below),
- **Delete…**: "The title leaves its library and the file is deleted on its home
  server (when the server is away, once it is back)." The panel never takes a
  deleted file in again.

#### Settings

**Settings** opens two fields:

| Field | Effect |
|---|---|
| **Largest file (GB)** | "Larger files are refused before they are sent. Default: 100 GB." Applies to uploads and to files the servers download. |
| **Move files of a server that is away (days)** | When a home server has been away this many days, each of its files gets a new home server, copied from its mirror. A removed server's files move at once. 0: never by itself. Default: 3. |

#### Moving to another server

"Use this when the file's server is gone for good or should no longer keep it."

1. **File actions › Move to another server…**
2. **New server**: **Automatic** (a mirror of the file if it can take it, else
   the server with the most free space) or a server.
3. **Move**.

The new server copies the file, with its subtitles, from a server that has it
and becomes its home server. Viewers keep watching meanwhile. Below the state
you see the step, e.g. "To {server}: copying the file". The old copy is deleted
once its server is back. After several failed copies the panel gives up: "The
move was given up after several failed copies. Use Move to try again."

#### Older devices: a line's VOD mode

Older set-top boxes do not play HEVC or some sound formats. For that every line
has the field **Movies and series on the stream servers** in the line form (for
the team only):

| Value | Effect |
|---|---|
| **Automatic** (default) | MAG lines get the copy for older devices, all other lines the file as it is. |
| **The file as it is** | The device plays the original file. |
| **A copy for older devices** | A file older devices cannot play is converted once into a copy with H.264 and stereo sound the first time it is asked for. Until it is ready the device hears that it is being prepared. |

#### Subtitles

The import reads a file's text subtitles as WebVTT and offers them as subtitle
tracks to players that ask for a movie as HLS (`.m3u8`). Picture subtitles are
skipped. The install and every agent update switch this on, together with the
HLS version of each movie and a poster image; a server whose agent
configuration switched them off on purpose keeps that. A move (see "Moving to
another server") takes existing subtitles along.

---

## 5. Movies and series

**Library › Movies** and **Library › Series** show every title of your
libraries in one place, whatever it came from. Nothing is moved between
sources: a badge on each title shows where it comes from. There are two:

| Badge | Where the title comes from |
|---|---|
| **On server** (green, with a disk) | Files on your servers' disks (a VOD OS library with folders). Players stream them from your servers. |
| **M3U** | Everything else: players are sent to a URL elsewhere. Hovering the badge names the exact source: **Remote** (a library with URLs, e.g. series from a playlist import, section 4.2, or titles added by hand), **XUI import** (chapter [XUI migration](./xui-migration.md)), the provider's name (a VOD stream of a provider line, **Streams › Providers**) or **M3U** (a VOD stream of a playlist imported without a provider line, or added by hand). |

The **Any source** filter has the same two choices: **On server** and **M3U**.

VOD streams become library titles by themselves (chapter
[VOD and custom channels](./vod-and-custom-channels.md), section 2.4). The few
that stay VOD streams are listed and counted here too; clicking one opens its
stream page. Their own list, with the bulk actions (provider), opens
with the **VOD Streams** button at the top of **Library › Movies**.

**Metadata (TMDB).** Every new title gets its poster, description and rating
from TMDB once by itself, whether it came from the stream servers, a playlist,
a provider or the XUI importer. It comes in the category's content language,
else the library's. Later fetches are up to you. The **TMDB** button at the top
offers **Fetch missing metadata** (titles without a match, poster or
description) and **Fetch all metadata again**. While titles wait, a line shows
how many are left and how fast they are fetched; **Stop** ends the scan (new
titles still get theirs). The speed (default 10 requests per second) and an
optional refresh every N days are set on the TMDB card under **Settings ›
Integrations**.


### 5.1 The list

- Switch the view between **Posters** and **Table**.
- The tabs filter by state: **All**, **In the library** and **Not matched**.
  For series also **No files**.
- There is also the search, filters for source (with the number of titles
  of each), library and quality, and the sort order.
- VOD streams have no library: they appear under **All** libraries only. Their
  quality is not known, so the quality filter leaves them out. They cannot be
  selected for the bulk actions of section 5.3.

A poster shows how many people are watching and whether there are open
requests. The table also shows the categories and bouquets. **No bouquet**
means only lines without bouquets see the title.

If there is no library of this kind yet, the page shows **No movie library
yet** with a link to **Libraries** (for movies only when there are no VOD
streams either).

### 5.2 A title's page

At the top are the poster, description, rating and the buttons:

| Button | Effect |
|---|---|
| **Play** | Plays the file in the browser. If the browser cannot play the format, the players still can. |
| **Library details** | Files and technical details of the library entry |

Below:

- **Files**: the files, with play.
- **In the apps**: which categories and bouquets the title is in.
- **Folder**: where the title's files are.

### 5.3 Many titles at once

When you select titles in the list, a bar appears with **Refresh metadata**:
it fetches the information from TMDB again.

---

## 6. Requests

Lines (from the apps) and resellers (from their panel) can request movies and
series. The team can create one too with **New request**. Every new request
sends a notification; nothing is approved automatically.

Under **Library › Requests** you filter by **Pending**, **Approved**,
**Available**, **Declined** and **All**. If several people ask for the same
title, the row shows the count.

- **Approve**: marks the request as approved. All open requests for the same
  title in the same language count as approved. The panel does not fetch the
  title: you add the file to a library yourself (section 4.6). Once the title
  is in the library, the requests change to **Available**.
- **Decline**: optionally with a **Reply**. The other open requests for the
  same title are declined too.

The **Settings** button on the Requests page (owner and admins) holds
**Allow requests**, which switches requests off, and **Requests per requester
and day**, which limits them (default 10, 0 = no limit). A request is also refused if
there is no matching library, the movie is already in the library, or the same
requester already has an open request for it.

---

## 7. Player preview

**Library › Player preview** shows what a line sees under Movies and Series:
the categories in their order, with their titles.

1. **Show**: Movies or Series.
2. **As seen by**: **A line** (then choose the line), **Bouquets** (then choose
   the bouquets) or **No bouquets**.

If a line is missing a library, the page names it: "Not reached by these
bouquets: …". Each category is marked **automatic** (from the library's
category setting) or **manual**. The page changes nothing.

---

## 8. Who can do what?

| Role | Library |
|---|---|
| **Owner**, **Admin** | everything |
| **Staff** | by the **Movies & series** right: read, or change too. **Requests** depend on the **Requests & reports** right. |
| **Viewer** | sees everything, changes nothing. |
| **Reseller** | only **Requests**: make and see their own requests (chapter [The reseller panel](./reseller-panel.md)) |

The panel shows Approve and Decline only to the Owner and Admins.

---

## 9. Frequently asked questions

**A movie is in the library but not in the app.**
Look at the **In the apps** card on the title's page or open the **Player
preview** for that line. Usually the library is in none of the line's bouquets
(section 4.3).

**Can the panel download a missing title for me?**
No. The panel only plays files you bring yourself. Import them on the stream
servers (section 4.6); a request for the title changes to **Available** once
it is in the library.
