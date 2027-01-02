---
description: "Your own movies and series in IPTV OS (BETA): libraries on your servers, Movies and Series, requests."
---

# Library: movies and series (BETA)

The **Library** holds every movie and series of the panel: files of your own on
your stream servers, and links from the playlists of your providers. The panel
matches them to titles, fetches posters and descriptions and shows them in the
apps under Movies and Series. The panel does not search for or download titles.

This chapter covers setup and day-to-day work. The running example is a movie
library "Movies EN" with the movie "The Sample Case" and a series library with
the series "The Sample Detectives".

> **BETA:** Every menu item under **Library** carries the **Beta** badge
> ("works, not fully proven yet"). Try new settings on a few titles first.

Movies and episodes of a playlist become titles of the library by themselves;
the few that do not are in the chapter
[VOD & custom channels](./vod-and-custom-channels.md).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Library** | Movies **or** series in one language, e.g. "Movies EN". Its titles are links (URLs), also to files on your stream servers. |
| **Link** | The address a title is played from, usually at your provider. A title can have several links and files. |
| **Request** | A title wish from a line or a reseller that you approve or decline. |
| **TMDB** | The Movie Database: supplies titles, posters, descriptions and episode lists. |

In short:

> **Your file or a playlist → library → stream server → apps.**

---

## 2. What you need

The library is built on three parts. The page **Library › VOD OS** checks
them for you (section 3). Set them up in this order:

| Step | Where | What for |
|---|---|---|
| 1. TMDB key | **Settings › Integrations** (chapter [Settings](./settings.md)) | Posters and descriptions |
| 2. Stream servers | **Monitor › Servers** (chapter [Servers](./servers.md)) and the card **Files on the stream servers** on the **Libraries** page (section 4.6) | Delivery of the titles, disk space for files of your own |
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
| **Libraries** | there is no library yet | – |
| **Servers for your own files** | – | a server cannot take files now (it is named) |
| **Disk space** | a disk has no room for new files | a disk has little room left |

Links from playlists need no server that keeps files: without one the tile says
"No connected stream server keeps files. Titles of a playlist play without one."
and **Disk space** is missing.

### 3.2 Numbers and suggestions

The tiles below count **Movies**, **Series**, **Episodes**, the size and the
open **Requests**. A click opens the matching page. There is also a chart
**Added in the last 30 days** and the split by **Quality**.

The **Suggestions** card says what could be better, for example:

- titles are not matched with TMDB,
- the provider no longer lists a movie or episodes of a series (section 5.4),
- a movie or an episode has a faulty file (section 4.6),
- titles do not play because their provider is switched off,
- movies have more than one file on your servers,
- a disk is nearly full.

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

### 4.2 Where the titles come from and where they play from

The titles of a library come from a playlist import, a move from another panel,
the API or the files imported on the stream servers (section 4.6).

**Where a link plays from** is set per title, not per library:

- A movie or episode plays from the stream servers chosen for it. You choose
  them in the import (chapter [M3U import & providers](./import-and-providers.md)),
  on the title's page or for many titles at once (sections 5.2 and 5.3).
- With no server chosen it plays from Main.
- When none of the chosen servers can take a viewer, Main passes the title on.

The chosen server opens the connection to the provider. If the provider allows
only certain IP addresses, that server's address must be one of them. User
agent, referer and the proxy of the provider apply there too. The player only
sees an address of your panel or your server, never the provider's.

**The provider's connection limit** covers movies and episodes together with the
channels, when the provider has a limit and **Enforce the connection limit** is
on. Each viewer of a title takes one connection. When none is free, the viewer
gets an error. Seeking keeps the connection. About 10 seconds after the player
stops reading it is free again, so a paused movie gives its place back and needs
a free connection to go on.

**Files of your own** play from the server that has them, or from one with a VOD
cache (section 4.6).

**How fast a title is sent** is set for the whole panel under **Settings ›
Streaming › Delivery speed of movies and episodes** (chapter
[Settings](./settings.md), section 6.1). It stands at **As fast as the player
reads** until you change it: a player that asks for a whole file gets it as fast
as the network allows. With a multiple of the bitrate, a program that downloads
whole files no longer fills the network line of your servers, and copying the
library takes a share of every film's length. A viewer notices nothing:

- The first three minutes of a film go out at once, so it starts and the player
  fills its buffer as before. After a pause the player again gets up to three
  minutes at once.
- After that the film comes at the chosen multiple of its own bitrate. A player
  that plays reads less than that, also at double speed. A two-hour film at
  **5 × the bitrate** takes about 24 minutes to fetch whole.
- Every new request of the player starts at once, and a skip gets 6 seconds of
  film at once, sixty times in a row and once a second after that. Skipping
  through a film is as fast as before.
- Short answers are never held back: the index at the end of a file, playlists,
  subtitles and pictures.
- The speed belongs to the viewer of a title, which is the line at its address
  (with IPv6 its /64 network). A player that opens several connections, or asks
  for the title again, does not get more. Two viewers of one line at the same
  address who watch the same film get twice the speed together.

**Which titles are slowed.** Only a file whose bitrate the panel knows for
certain: a file imported into your library (Watch Folder, address or upload,
section 4.6), whose length the stream server measured. Not slowed, whatever you
set:

- titles passed on from a provider. Their length comes from the provider or from
  metadata and can be far from the file's, and a film sent by a wrong length
  would stall;
- a file whose size and length give less than 1 Mbit/s or more than 150 Mbit/s;
- the version of a file made for older players, and the HLS form of a file that
  has such a version;
- the preview in the panel, lines of the restream kind, and copies of files
  between your stream servers.

A stream server with an older agent sends as fast as the player reads until you
update it (chapter [Servers](./servers.md)).

> **Note:** A film with minutes far above three times its average bitrate could
> wait at **3 × the bitrate** once the three minutes in reserve are used up. If a
> film of your own stalls with the setting on and plays with it off, choose a
> higher multiple.

A line that fetches far more of the library than it can watch shows up under
**Restream suspects** (chapter [Incidents & restream](./incidents-and-restream.md),
section 3.1).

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
  title of its library. Its details come from TMDB.
- Viewers play the movie from a stream server; other servers fetch it from the
  home server or mirror the first time it is asked for and keep a copy.

The top of the card says "Home servers: {homes}. Caches: {caches}." with the
free space of each home server. Notes appear when something is missing, for
example:

- "{server} has no VOD library yet. It gets one with its next agent update."
- "The VOD disk of {server} is almost full ({free} free). New files go to
  servers with more room."
- "The disk of the library on {server} is not there. …" (section "The disk is
  not there" below)
- "Imports on {server} wait: its disk is so full that catch-up recordings are
  being deleted, …": recordings and films share a disk. An import would cost
  more catch-up, so imports and downloads go on once there is room again. New
  files go to another server that has room.
- "FFmpeg is missing on {server}, so its imports wait. Updating its agent
  installs it."
- "No library with the source “URLs” yet. Add one under Libraries: the titles go
  there." (section 4.1)

#### Importing a file

1. **Import file**.
2. **Library**: a library with the source "URLs" for movies or series. Series
   files need the season and episode in their name, e.g.
   `Sample Show S01E02.mkv`. `Sample Show E02.mkv` is season 1. A file with two
   episodes (`Sample Show S01E01E02.mkv`) plays for both. With
   `{tmdb-12345}` in the name the panel takes exactly that title from TMDB, for
   movies and series. `{imdb-tt1234567}`, and for series `{tvdb-12345}`, work
   the same way: the panel asks TMDB which title has that IMDb or TVDB id, and
   searches by name only when TMDB knows none. Nothing is asked of IMDb or TVDB
   themselves.
   A series whose files are numbered through over all seasons
   (`Sample Show E137.mkv` or `Sample Show S01E137.mkv`) is stored as season 1
   with those numbers. When TMDB keeps the series in several seasons and a
   number is higher than its season 1 reaches, each episode gets the details
   of the episode TMDB has at that place: by the series' absolute order where
   TMDB has one, else by its seasons in the order they were aired, without
   specials. The episodes keep their numbers in the apps. A series you keep in
   seasons yourself is not touched.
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
| **Title** | Title or file name, below it where it came from: **from a URL**, **from the server**, **uploaded**, **Watch Folder** or **from a recording** |
| **State** | See below; below it the step ("Step: …") or the error |
| **Server** | The home server, "Away, last seen {time}" when it cannot be reached, and "Mirror: {names}" |
| **Size**, **Added** | |

| State | Meaning |
|---|---|
| **Queued** | Waiting for the import, or being downloaded. |
| **Importing** | The home server checks and prepares the file. |
| **Ready** | Playable and a title of its library. |
| **Faulty file** | The file is there as a title, but something is wrong with it (see "Faulty files"). |
| **Failed** | The reason is below, e.g. "The file is larger than the limit for imports." or "The server has no room for this file." |
| **Duplicate** | The same file exists already; it is not imported again. |
| **Moving** | The file moves to another server (see "Moving to another server"). |
| **Deleting** | The file is being deleted on its home server. |

The **File actions** menu:

- **Import again** (when **Failed**),
- **Replace file** (see "Faulty files" below),
- **Move to another server…** and **Stop moving** (see "Moving to another server" below),
- **Delete…**: "The title leaves its library and the file is deleted on its home
  server (when the server is away, once it is back)." The panel never takes a
  deleted file in again.

#### Faulty files

A movie on your own servers has no second source. So each home server checks its
files by itself and the panel tells you when one is faulty:

- every hour: is the file there, and as long as it was,
- once a week: is its content still the one that was imported (its beginning and
  its end),
- once after the import: short parts all over the file are decoded.

A file that a viewer could not be given is checked at once. The check never
deletes anything and never stops a title from playing.

| Shown | What to do |
|---|---|
| "The file is no longer on the server's disk." | Replace or delete it. |
| "The server cannot read the file. Its disk may be failing." | Look at the server's disk first, then replace the file. |
| "The file is not the one that was imported: its content has changed." | Replace it. |
| "The file ends too early: it plays {got} of {want}." | The download was probably incomplete. Download it again from its source and replace it. |
| "There is no picture in the file." | Replace it. |
| "Parts of the file are damaged: picture or sound can freeze or break up." | Replace it. |

You see it on the title's page, on the poster and in the list of the files. The
tab **Faulty file** under **Movies** and **Series** shows all of them, VOD OS
counts them, and a server with faulty files raises an incident.

On the title's page, the file has these actions:

- **Replace file**: choose a URL, a file on the server or an upload, as for an
  import. "The new file is imported first. Once it is ready it takes over the
  title, and the old file is deleted. Posters, categories, favorites and where
  viewers stopped stay." The name of the new file does not matter.
  Before it takes over, its server checks the new file too. If something is wrong
  with it, the old file stays: **Delete the new file** and import another one, or
  take it all the same with **Use the new file**.
- **Delete file**: a movie or an episode without another file leaves the library.
- **Check again**: the home server checks the file at once, e.g. after you put the
  right file back.

For many titles at once, select them in the tab **Faulty file** (section 5.3).

**Check again** and **Delete file** take the right for **Movies & series**.
**Replace file** is an import and takes the right for the servers.

The decoding looks at samples. Damage between two of them is not noticed. A file
that is shorter than its source stated is judged by its picture and sound;
subtitles that go on longer do not count. Servers check their files after their
next agent update.

#### The disk is not there

Each library has a small hidden file, `.iptvos-library`, by which its server
knows the disk. When a disk is not mounted, after a restart for example, the
server sees that the library is missing. Until the disk is back:

- its files are not marked as faulty,
- nothing is imported there and nothing is deleted; running imports wait,
- the card names the server.

What to do: mount the disk again. Within a minute the server notices, goes on with
its imports and checks the files that were marked before. If the card still names the
server after a few minutes, restart its agent: `systemctl restart iptvos-agent`.

Moved or restored the library? Copy the whole folder, with the hidden file.
Without that file the server still takes the folder as its library when most of
its files are there.

Is the disk lost, and the library is to start empty? Run this on the server, with
the library's folder (`<disk>/iptvos-vod/library`, or
`/var/lib/iptvos/agent/vod/library`):

```bash
mkdir -p <disk>/iptvos-vod/library
touch <disk>/iptvos-vod/library/.iptvos-library
chown -R iptvos: <disk>/iptvos-vod
```

An empty file of that name says: this is the library now. The files that were lost
are then marked as faulty, and you can delete or replace them. If the agent's own data
(`state`, beside the library) was on the lost disk too, the server no longer knows
them: they are not marked. Delete those titles and import them again.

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

Subtitle files that lie next to a movie or an episode on the server are taken
too, `.srt` and `.vtt`:

| File | Becomes |
| --- | --- |
| `Movie.srt` | Subtitles without a language |
| `Movie.en.srt`, `Movie.eng.srt`, `Movie.english.srt` | English subtitles |
| `Movie.en.forced.srt` | English subtitles for the foreign parts only |
| `Subs/English.srt` | English subtitles, when the movie is the only video in its folder |

The name in front has to be the video's own. The files have to be there
**when the video is imported**: copy them first or together with it. One that
is added later is not picked up. UTF-8 is best; an older file in another
encoding is converted by the language in its name. Files over 2 MB, ones without
readable times and more than 32 per movie are left out; the movie is imported
all the same.

Subtitles can also be added to a title **after** its import, by upload or from
OpenSubtitles: section 5.2, "Subtitles".

### 4.7 Watch Folders

A **Watch Folder** is a directory on a stream server that the server looks
through for new movies and series. What you copy into it becomes a title of a
library by itself. The card **Watch Folders** is at the bottom of the
**Libraries** page, below **Files on the stream servers**: "Directories on the
stream servers that are scanned for new movies and series. A server only reads
them; removing a folder here deletes no file and no title."

A server only reads a Watch Folder. It never writes, moves or deletes anything
in it: the import makes its own copy in the server's library.

#### Adding a folder

1. **Add Watch Folder**.
2. **Stream server**: "Servers that are connected and have a VOD library."
3. **Path**: "A directory below one of the directories allowed on this server
   (watch_roots in its config file). Pick it below or type it." The list below
   the field shows the allowed directories of the server and, one click
   further, the directories in them. It shows names of directories only, never
   files, and at most 200 per directory.
4. **Contains**: **movies** or **series**. Series files need the season and
   episode in their name (`Sample Show S01E02.mkv`), as for every import.
5. **Library**: "New titles from this folder are added to this library." A
   library with the source "URLs" of the same kind.
6. **Categories** (optional): "New titles are also put into these categories of
   your own. The first one is their primary category." Choose one or several;
   **Make primary** on a chosen one puts it first. A file that belongs to a
   title you placed in a category already leaves that title where it is.
7. **Bouquets** (optional, with a category only): "The categories are kept in
   these bouquets, so lines with them see the new titles." A bouquet holds
   categories, not single titles; that is why the field needs a category.
8. **Content language** (optional): "The language of new titles: their details
   are loaded in it, and a title that is there in another language gets a
   version in this one." Without it the library's language counts. A folder
   with the German files and one with the English files of the same movies so
   give one movie in two versions (section 5.5).
9. **Add Watch Folder**. The server checks the path itself and scans the folder
   at once.

A server takes up to 200 Watch Folders. The server, the path and the kind of a
folder cannot be changed later: remove the folder and add it again. **Edit…** changes the library, the category, the
bouquets and the language. These count for titles that come in from then on;
titles that are in the library already stay as they are.

#### Which directories are allowed

The panel tells a server a path on its disk, so the server decides by itself
what it accepts, whatever the panel sends:

- only directories below one of its **allowed directories**. These are set on
  the server, in `/etc/iptvos/agent.json`, and cannot be set in the panel:

  ```json
  "vod": { "watch_roots": ["/srv/media", "/mnt/nas"] }
  ```

  After a change restart the agent: `systemctl restart iptvos-agent`. Without
  `watch_roots` the only allowed directory is `watch` next to the library the
  install made (`/var/lib/iptvos/agent/vod/watch`, or
  `<disk>/iptvos-vod/watch`). `"watch_roots": []` allows none, and a server
  whose config says `"watch_folders": []` has none by itself either. For a
  path outside the allowed directories the server always gives the same
  answer, whether something is there or not.
- no `..` in the path, and no link that leads out of an allowed directory. A
  scan does not follow links inside a folder either.
- nothing in the system's directories (`/etc`, `/usr`, `/root`, `/boot`,
  `/var/log` and the like), and not the server's own library, cache,
  recordings or the agent's own data (`/var/lib/iptvos/agent`; the `watch`
  directory in it is allowed).
- no folder inside another Watch Folder, also not under another spelling of
  the same directory.
- upper and lower case count: `/srv/Media` is not `/srv/media`.

A folder the server does not accept is shown as **Refused by the server**, with
the reason; nothing in it is read. The agent runs without access to `/home`,
so a directory there cannot be a Watch Folder.

#### The list

| Column | Content |
|---|---|
| **Folder** | The path, below it the server, the kind and the library, or **server config** for a folder from the server's config file |
| **State** | See below |
| **Last scan** | When, and "{found} found · {new} new · {skipped} skipped" |

| State | Meaning |
|---|---|
| **Watching** | The server scans the folder. |
| **Off** | Switched off here: the server does not scan it. |
| **Sending…** | The server has not confirmed the folder yet. Takes a few seconds. |
| **Refused by the server** | The server does not accept the path; the reason is below. |
| **Last scan failed** | The folder could not be read; the reason is below, e.g. "The directory is not there. Is the drive mounted?" |
| **Server not connected** | The folder's server is away. It goes on scanning what it last knew, and the panel takes up the results once it is back. |
| **No VOD library** | The server has no library (chapter [Servers](./servers.md)). |
| **Update this stream server** | Its agent is too old for Watch Folders in the panel: **Servers → Update agent**. Folders from its config file go on working. |

The **Folder actions** menu of a folder:

- **Scan now**: "The scan has started." The result is in the list a moment later.
- **Dry run…**: "What a scan would import now, and under which title. Nothing
  is imported." Use it before you switch on a large folder, or to see how the
  panel reads your file names. "No title can be read from this name" marks a
  series file without season and episode.
- **Last result…**: the numbers of the last scan and its files.
- **Edit…**, **Switch off** / **Switch on**.
- **Remove…**: "The server stops scanning this directory. Its files, the
  library's files and the titles stay."
- **Manage in the panel…** (folders from the server's config only, see below).

#### The result of a scan

| Row | Meaning |
|---|---|
| **Scanned**, **Took** | When the scan ended and how long it took |
| **Video files found** | All video files in the folder |
| **New, now importing** (dry run: **Would be imported**) | Files taken by this scan. They appear in the card **Files on the stream servers**. |
| **Already imported** | Files the server knows |
| **Still being written** | The file changed since the server last looked, or is a partial download (`.part`, `.tmp`, `.crdownload`, `.!qb`). It is taken once it stays the same. |
| **Not readable** | The server may not read the file. Check its permissions. |
| **Not a video file** | Other files. Subtitles, pictures and info files next to a video are not counted. |
| **Deleted in the panel before** | You deleted this file from the library. A Watch Folder does not bring it back, under another name either: the server knows the file by its content. A file that was changed counts as a new one. To have it again, import it yourself: **Import file**, **A file on the server (Watch Folder)**, section 4.6. |
| **Duplicate of a library file** | The same content is in the library already. |
| **Import failed before** | The import of this file failed; **Import again** is in the card **Files on the stream servers**. |
| **A link, not followed** | A link to a file or directory. |
| **Complete, taken in the next pass** | A scan takes at most 500 new files at a time. The rest follows by itself, two seconds later each time, and the number goes down. |

Below the numbers the result lists up to 200 files by name with what became
of each: "Only the first files are listed."

#### Files that are still being copied, network drives, large folders

- A file is taken only when its size and time have stayed the same between two
  looks. A periodic scan compares with the scan before; **Scan now**, and the
  first scan of a folder you just added, look at new files a second time after
  ten seconds. A file nobody has written to for as long as the two looks are
  apart is complete and is taken at the first look. A copy that stalls for
  longer than that and then goes on can still be taken too early: copy under
  a name ending in `.part` and rename at the end, as most download tools do.
- The import takes regular files only. A link or a pipe that is put in a
  file's place after the scan is not followed and not read.
- The server does not wait for change events of the file system. It looks
  through each folder every five minutes (`watch_interval` in the agent's
  config), so folders on NFS or SMB drives work the same as local ones.
- A scan reads names, sizes and times only. A file the server knows is not
  opened again. After every 256 entries the scan rests for as long as they
  took, so that it uses at most about half of one disk's time. Queuing the
  new files rests in the same way after every file, and one pass queues at
  most 500; a folder with more goes on by itself. The imports themselves run
  one after another in the server's import queue, below the priority of
  viewers.

#### When a drive is not mounted

A folder that is suddenly gone or empty usually means that its drive is not
mounted. Nothing happens to your library then:

- a Watch Folder only brings files in. No title and no file of the library is
  removed or marked as missing because its source file is gone;
- the result says so: **Last scan failed** with "The directory is not there. Is
  the drive mounted?", or, for a day, "The folder was empty, although it had
  files before. Is the drive mounted?", both with "No title and no library file was removed
  or marked as missing because of this.";
- once the drive is back the next scan goes on. Files it knows are not
  imported twice.

The library's own disk is another matter: see "The disk is not there" in
section 4.6.

#### Folders from the server's config file

A server can have Watch Folders in its config file (`watch_folders` in
`/etc/iptvos/agent.json`); the install gives each server two,
`…/watch/movies` and `…/watch/series`. They go on working exactly as before
and are listed with **server config**. Their files go to the first library of
their kind. You can scan them, make a dry run and see their result, but not
change them here.

To manage one in the panel: **Manage in the panel…**, choose the library and
what else its titles get, **Take over**. "From now on the panel's settings
count for it; files that were imported before are not imported again. Remove
it here later and the config file counts again." Nothing has to be changed on
the server. To stop a config folder for good, take it over and switch it off,
or delete it from the config file.

A server that is not updated yet keeps scanning its config folders; the panel
shows **Update this stream server** in place of the functions.

---

## 5. Movies and series

**Library › Movies** and **Library › Series** show every title of your
libraries in one place, whatever it came from. Nothing is moved between
sources: a badge on each title shows where it comes from. There are two:

| Badge | Where the title comes from |
|---|---|
| **On server** (green, with a disk) | Files on your stream servers (section 4.6). |
| **M3U** | A link: from a playlist import, the XUI importer (chapter [XUI migration](./xui-migration.md)) or a provider line (**Streams › Providers**). Hovering the badge names the exact source. |

The **Any source** filter has the same two choices: **On server** and **M3U**.

VOD streams become library titles by themselves (chapter
[VOD and custom channels](./vod-and-custom-channels.md), section 2.4). The few
that stay VOD streams are listed and counted here too; clicking one opens its
stream page. Their own list, with the bulk actions (provider), opens
with the **VOD Streams** button at the top of **Library › Movies**.

**Metadata (TMDB).** Every new title gets its poster, description and rating
from TMDB once by itself, whether it came from the stream servers, a playlist,
a provider or the XUI importer. It comes in the category's content language,
else the library's. What TMDB does not have, e.g. a poster, stays as the playlist
gave it. Later fetches are up to you. The **TMDB** button at the top
offers **Fetch missing metadata** (titles without a match, poster or
description) and **Fetch all metadata again**. While titles wait, a line shows
how many are left and how fast they are fetched; **Stop** ends the scan (new
titles still get theirs). The speed (default 10 requests per second) and an
optional refresh every N days are set on the TMDB card under **Settings ›
Integrations**.


### 5.1 The list

- Switch the view between **Posters** and **Table**.
- The tabs filter by state: **All**, **Faulty file**
  (section 4.6), **No longer listed** (section 5.4) and
  **Not matched**. For series also **No files**.
- There is also the search, filters for source (with the number of titles
  of each), library and quality, and the sort order. **Unknown quality** finds
  links whose name does not say it.
- VOD streams have no library: they appear under **All** libraries only. They
  cannot be selected for the bulk actions of section 5.3.

A poster shows how many people are watching and whether there are open
requests. The table also shows the categories, the bouquets and the servers a title
plays from. **No bouquet**
means only lines without bouquets see the title.

Without any titles the page offers **Import M3U** and **Libraries**: the import
makes the library if there is none.

**Pick from a provider.** To add one movie or one series without importing a
whole group, click **Pick from a provider** above the list of **Movies** or
**Series**. Type a name, with the year if you like, and choose **All
providers** or one of them. The panel searches the playlists it has loaded
already: nothing is downloaded for the search, and a provider without a loaded
playlist is named above the results (**Reload playlist** on its page loads
it). Each result shows its cover, the provider and group it is from, the
quality and language its name or group states, and **In the library** when you
have it already; a series shows its seasons and episodes. At most 50 results
are shown: type more of the name to narrow them. Tick the titles, choose the
**Category** the apps list them in and the **Library** (**As an import** is
the library the playlist import uses), then click the button that names how
many you ticked (**Add 3**). The titles come in
the way an import adds them: a series with all the episodes the playlist has
for it, details from TMDB right after. What is in the library already is not
added again. A movie you put into a category for adults, or whose address needs
a user agent or referer, stays a VOD stream, as after an import: the message
says so, and **In the library** counts it too. A series you have already and
pick from another group gets that group's episodes and is in the category you
chose as well. A staff account needs the rights **Movies & series** and
**Channels** to add titles this way. If **Automatic additions** is on for the provider, new entries of a
group you picked from are added from then on, as after an import.

### 5.2 A title's page

A click on a title opens its page. It also opens for titles TMDB does not know.
At the top are the poster, description and rating; for a movie also **Play**,
which plays it in the browser. If the browser cannot play the format, the
players still can.

The **Actions** menu:

| Action | Effect |
|---|---|
| **Fix match…** | Pick the right title from TMDB. Search by title, or type the title's TMDB number or paste its link from themoviedb.org. |
| **Edit details…** | Type the details yourself, see "Details by hand" below. |
| **Reload metadata** | Fetches poster and texts from TMDB again. Fields you typed yourself stay. |
| **Move to another library…** | "The title keeps its links, servers and category. Its automatic categories and bouquets become those of the new library." Appears when there is another library of the same kind. |
| **Split by language…** | See below. Appears when the title has more than one link. |
| **Delete title…** | "The title and its links go away, in the apps too, and custom channels lose it. Files on your stream servers stay there. Importing the playlist again adds the title again." |

**Links and files** (for a series below each episode) shows every link and file
with its quality, its provider, its name in the playlist and where it **plays
from**. Each has a play button. For a link the menu has:

- **Edit link…**: the address, **User agent** and **Referer**. A link with a
  changed address shows **Edited by hand**: downloads and imports of the playlist
  no longer update it. On another host it also no longer belongs to the provider.
- **Use the playlist's link**: for a link edited by hand. It gets the address it
  has in the playlist and follows the playlist again. **User agent** and
  **Referer** become the playlist's, too.
- **Remove link…**: when the title has another link or file.

For a file on your servers it has **Replace file**, **Check again** and **Delete
file** (section 4.6, "Faulty files").

**Plays from** names the servers. **Servers…** changes them for all links of the
title: tick the servers, or none for Main (section 4.2).

**Subtitles** lists the subtitles of a movie; for a series, the button with the
subtitle symbol next to an episode opens the same list for that episode. A
subtitle that came with the file (in it, or as a file beside it at the import)
shows **From the file** and cannot be changed here. The ones you add show
**Uploaded** or **OpenSubtitles**. Per language a title has at most one added
subtitle with the whole text and one **Forced** (only the foreign-language
parts); a new one of the same kind replaces it. A movie or an episode takes at
most 32 added subtitles; beyond that the panel says "This title already has 32
added subtitles, the most a title can have. Delete one first."

- **Upload**: a `.srt` or `.vtt` file of at most 1 MB, with its **Language**;
  tick **Only the foreign-language parts (forced)** or **For the hearing
  impaired** where that is what it is. The panel reads UTF-8, UTF-16 and the
  older character set of the language, keeps bold, italic and underlined and
  removes every other markup. Archives, HTML pages and files without readable
  times are refused with the reason.
- **Search subtitles**: needs the OpenSubtitles account (chapter
  [Settings](./settings.md), section 4) and a title with a TMDB or IMDb number.
  Choose the **Language**; the list shows each file's release name, its
  downloads and the marks **Trusted uploader**, **Hearing
  impaired**, **Forced** and **Machine-translated** (those only with **Machine
  translations too**). Searching costs nothing; **Take** uses one download of
  your account. The window says how many are left. If the panel says
  "OpenSubtitles counted the download, but the file did not arrive", try again
  a few minutes later: the panel first reads the same link again, which costs
  no download.
- In a subtitle's menu: **Replace with a file**, **Search another** and
  **Delete**.
- For a series the card has **Get missing subtitles**: choose the **Season**,
  and every episode of it that has no subtitle in one of the wanted languages
  gets one, one after the other, as far as the account's downloads go. What
  could not be found yet is asked about again later.

How an added subtitle reaches the viewers:

| The title plays from | What happens |
|---|---|
| a file on your stream servers | The file gets the subtitle within about a minute, on its server and then on every server that holds a copy; the film is not converted again. It stays when you **Replace file** and goes when you delete it. The card says which players see it: "Apps show added subtitles when they play the HLS address (.m3u8); the plain file address (.mp4) carries none." If the file has a subtitle of its own in the same language, the added one is listed after it with a number ("eng 2"); a player that picks by language takes the file's own, the viewer can choose the other. |
| a link of a provider | "This title plays from a link, not from a file on your stream servers. Added subtitles show in the web player only; apps and other players get the link as it is, without them." The web player shows them also when it runs on another address than the panel. The panel fetches nothing for such titles by itself. |

If the card says **Update this stream server**, that server runs an older
version; update it (chapter [Servers](./servers.md)) and the subtitles follow.
Titles of adult libraries get no subtitles here.

**In the apps** shows the categories and bouquets. Under **Categories in the
apps** you place the title in one or several categories by hand; it stays in the
automatic categories of its library as well. The category with the star is the
**Primary category**: apps that know only one category per title (and playlists)
show it there, while each of its categories lists it when an app opens that
category, and "all" names it once. Click the star of another category to make
that one primary. A line that has the title through one of its bouquets'
categories sees it in those of your categories that are in its bouquets, not in
the others. With no category chosen the title is in its automatic ones
alone. A later import leaves categories you set as they are. If somebody else
changed the categories while you had the page open, your change is not saved: the
page says so and shows the new ones, and you make your change again.

**Titles in two languages.** The same movie or series from a German and an
English group are two titles, each with its own category and links. An import of
an earlier version may have put both into one. **Split by language…** then shows
the languages found in the playlist groups and names, with the number of links
and episodes; **Split** gives each language a title of its own. Links whose
language is not known stay in the title. The panel never splits by itself.
What you typed by hand (see below) goes along: pictures, year, date, genres,
cast, director, country, runtime, rating and trailer stay your own in the new
title too, and a season keeps its own name, plot and poster. Title and plot are
texts of one language: the title that keeps its language keeps yours, the new
one gets its own from TMDB in its language and shows yours only until then. The
same goes for an episode's title and plot.

**Versions.** The **Versions** card lists the other titles that are the same
movie or series, each with its library, language and quality (section 5.5).
**Same title as…** makes this title a version of another one you search for,
**Separate** takes it out again, **Group automatically** takes back what you
decided by hand, and **Make main version** in a version's menu names the one a
line gets when nothing says which language it wants.

**Details by hand.** For your own recordings, sport, or titles TMDB does not
know, **Edit details…** opens every field: **Title**, **Year**, **Release
date**, **Plot**, **Genres**, **Cast**, **Director**, **Country**, **Runtime**,
**Rating**, **Age rating**, **Trailer**, **Poster** and **Backdrop**. For a picture, type an
address (`https://…`) or click **Upload…** and choose a PNG or JPEG of at most
4 MB; the panel makes large pictures smaller and serves them from your server.
An uploaded picture that no title, season or episode uses any more is removed
from the server after a day.
**Trailer** takes the address of a YouTube video or its key.

**Age rating.** With its details a movie or series gets the age rating of one
country from TMDB: the country under **Settings › General › Country of the age
ratings**, and where that country has not rated the title, the next best one
that has. The panel keeps the age the rating stands for (0 to 21) and the
rating itself with its country, for example "PG-13 (US)"; a rating that names
no age it can read is left out. The title's page shows both. **Age rating** in
**Edit details…** takes an age by hand; empty means not rated. Like every
field typed there it stays yours until you give it back. Lines use the age for
their age lock (chapter [Lines](./lines.md), step 4), and the web player and
the portal show it on a title's page.

A title has its texts in one language: the one its details are fetched in (its
category's, else the library's). The window names it at the top.

A field you change becomes your own and shows **Your own**. **Reload metadata**,
the refresh by itself, **Fix match…** and a new import of the playlist no longer
change it; the other fields follow TMDB as before. **Use the found value** under
the field gives it back: it shows what TMDB found again, or nothing if nothing
was found, and follows TMDB from then on.

For a series, the pencil next to an episode edits its **Title**, **Plot**, **Air
date** and **Picture** in the same way. **Edit season…** gives the season a
**Name**, a **Plot** and a **Poster** of its own; empty, the apps name the season
by its number and show the poster of the series.

The apps, the portal and the web player show the changed details at once. Every
change is in the **Audit Log**. Titles of adult libraries cannot be edited here.

### 5.3 Many titles at once

When you select titles in the list, a bar appears:

| Button | Effect |
|---|---|
| **Refresh metadata** | Fetches the information from TMDB again. |
| **Category…** | **Add to this category**, **Remove from this category**, **Replace their categories with this one** (or with **Automatic (genre)**: out of all categories set by hand) or **Make this their primary category**. |
| **Servers…** | Sets the servers the links play from; none = Main. Titles with only files of your own are left out, and the panel says how many. |
| **Library…** | Moves the titles to another library of the same kind. |
| **Check files again** | Only with faulty files in the selection; the number says how many. Their home servers check them at once. |
| **Delete faulty files** | Also only then. Deletes these files from the servers' disks, after a question that says how many files go and how many titles leave the library with them. Healthy files and links stay, and so does a file that is being replaced. |
| **Delete…** | Deletes the titles and their links. Files on your stream servers stay there. |

Titles an action failed for stay selected, and the panel says why.

### 5.4 When the provider changes something

After every download of a playlist the panel compares the links of its provider
with it:

- **New host or new credentials**: the links get the new address by themselves.
  The titles keep their metadata, category and servers. Links you edited and
  links you added by hand stay as they are.
- **The address of a movie or episode now belongs to another one**: the panel
  sees it by the name in the playlist. The old title is **No longer listed**, and
  its link gets the mark **Link belongs to another title**: it no longer plays,
  and viewers do not see the title unless it has another link. The next import
  adds the new movie as a title of its own. Edit the old title's link or delete
  it. If the provider only gave the movie another name, choose **It is the same
  title** in the menu of the link; it plays again. Other quality or language tags
  in the name ("4K", "DE -") change nothing. If many names change at once and
  nothing else speaks for other movies, the panel takes it for a renamed playlist:
  the titles are only **No longer listed** and go on playing. Of titles imported
  before version 2.0.4 the panel may not know the playlist's name. It then
  switches a link off only when the other movie is beyond doubt: another name,
  and a year that does not fit or the old movie at a new address.
- **No longer in the playlist**: the title is marked **No longer listed** and may
  stop playing. Nothing is deleted. The mark goes away when the provider lists
  it again. The tab **No longer listed** shows all of them, e.g. to delete them.
- **An empty or much shorter playlist**: a playlist without entries counts as a
  failed download, and nothing changes. If less than half of the known links are
  in it, the others are marked only when they are missing from the next download
  as well.
- **Provider switched off**: its links do not play. The title shows **Provider
  off** and its page names the provider.
- **New movies and episodes** come with the next import of the playlist, not by
  themselves.

A series with a new episode moves up under "Recently added" in the apps.

### 5.5 One movie, several languages

The same movie from a German and an English group stays two titles, each with
its own links, category, bouquets and id. The panel only notes that they are
the same movie: they are **versions** of it. Nothing is merged, moved or
deleted, and every link and favourite that worked before still works.

**How titles become versions**

- **By themselves**: titles of the same kind with the same TMDB number are
  versions of each other, across libraries, as soon as their metadata is
  fetched. **Fix match…** moves a title to the versions of the movie you pick.
  Titles without a TMDB number stay alone, and so do titles of adult libraries.
- **For the titles you already have**: **Maintenance › Tools › One title per
  film** (chapter [Mass edit & tools](./mass-edit-and-tools.md), section 9).
- **By hand** on the **Versions** card of a title: **Same title as…** and
  **Separate**. What you decide by hand stays: no later fetch, no **Fix
  match…** and no run of the tool changes it. Only **Group automatically** on
  the same card takes it back: "What was decided by hand for this title is
  taken back. It goes with the other titles that have its TMDB id; without a
  TMDB id it stands alone."

Becoming versions changes nothing a viewer sees. As long as the setting below
is **Each language**, lists, ids, watch positions and connections are what they
were; only the details of a title also name its versions, which apps that do
not know them ignore.

**Split by language…** keeps the new titles as versions of the same movie. When
the panel folds a second copy of a title into the first one, the title that
stays keeps the copy's place among the versions.

**What the players list**

**Settings › General › A title in several languages** decides it for all lines;
a line can have its own setting (chapter [Lines](./lines.md)).

| Option | Effect |
|---|---|
| **Each language** | "Players list every language of a film or series as an entry of its own, as before." This is the default, and the lists are the same as without versions. |
| **One per title** | "Players list a film or series once, in the language of the line. The other languages stay playable and are offered as versions by players that show them." |

With **One per title** the apps, the playlist and the portal of a box list each
movie and series once, under the id of one version. The other versions are not
listed but still play and still answer with their details. A series shows the
episodes of the listed version; an episode or season only another version has
appears in its place and plays in that version's language.

**Under which id a movie is listed**, first match wins:

1. the **Content language** of the line,
2. the **Content language** of its bouquets, in the order of the bouquets,
3. the **Main version**, and if the line may not see it, the oldest version it
   may see.

What a viewer watches and the language of a device do not change this id, and a
version imported later never takes the place of one that fits as well. The id
stays until you change one of the three for the line, or the line loses the
version.

**Favourites and the setting.** Every id keeps playing and keeps answering, in
both settings. What can change is the list: when you switch a line to **One
per title**, or change its content language, that of its bouquets or the main
version, a movie can be listed under another id than before. A favourite an app
stored under the old id still plays. An app that shows only favourites it
finds in its list can drop it from the favourites until the viewer adds the
movie again. Back on **Each language** every id is listed again.

**Versions to choose from.** Apps that know versions show every version a line
may see, with language, quality and subtitles, and open one of them first,
first match wins: the version the viewer watched last, the content language of
the line, that of its bouquets, the language of the player or device if it
tells, the language of the category the title was opened from, the main
version. A series counts as watched in the version a player marked it in; an
episode the series lacks in that language and that was watched in another one
does not change it.

**In the web player.** On a line with **One per title** a movie or series
stands once in the lists, in **Continue watching**, under **Favorites** and in
the search, whichever of its versions was watched or marked; the search also
finds it under the title another version has. Its page shows the languages as
buttons below the description: "Deutsch", "English", and with the picture where
two have the same language ("English (1080p)", "English (4K)"). The page opens
with the version named first above. Where neither the line nor its bouquets
have a content language, the language the viewer chose last in this browser
counts as the player's, else the language of the browser. What a viewer
chooses on a title's page is kept for that title in this browser. The title,
the description and the list of episodes follow the chosen language.

While a title plays, **Audio & subtitles** holds the audio tracks of the file
and the other versions in one list, under **Audio**. A language the file has as
a track is not listed a second time, and a version with another picture names
it ("Deutsch (1080p)"), as the picture changes with it. Another version goes on
at the same position; in a shorter one at most two minutes before its end, and
in one that runs about 4 % faster or slower (25 instead of 24 pictures a second)
at the matching position. If it does not play, the player returns to the version
before and says so: "Français could not be played. Playback goes on in
Deutsch."

A series keeps its language, for the next episode too. An episode the series
does not have in that language plays in another one: its row names that
language, and the player says "This episode is not there in Deutsch. It plays
in English." While an episode plays, the list holds the versions that have this
episode.

On a line with **Each language** the lists stay as they are: every language is
an entry of its own, with its own position and favourite. The page of an entry
offers the other versions as buttons all the same and starts with the one that
was opened, so a viewer changes the language without looking for the other
entry.

**The customer's own language.** In the customer area, on the page of a line,
**Self service** has **Content language** for lines with **One per title**: one
of the content languages, or **From the provider**. It is the same value as the
**Content language** of the line in the panel, so the last one to save it sets
it; with **From the provider** the line has none of its own and the languages
of its bouquets count. A line may change it twenty times a day, and every
change is in the **Audit Log** (`lines.vod_language`). There is no setting for
a preferred subtitle language: the web player keeps the subtitles chosen last
per browser.

**The same language twice.** Two versions in one language are usually the same
movie in another quality (1080p and 4K) or another cut. Apps that know versions
offer both, told apart by their quality and their name. All other apps show one
of them with **One per title**: the main version, else the older one. To have
every app list both, use **Separate** on one of them: it is a movie of its own
again. **Edit details…** gives it a name that tells it apart.

A file with several audio tracks counts for each of its languages. The panel
reads the languages of the audio and subtitle tracks from the files it has
probed; for the files you already have this runs in the background after the
update.

**Rights.** A line sees, is offered and gets by default only the versions its
bouquets contain; the rules for adult content apply to each version. A line
with only the English library never sees the German version, also not as a
choice.

On a line with **Lock with PIN**, a version that counts as adult content and
one that does not stay two entries, also with **One per title**: neither names
the other, the adult one is never the default of the other, and its watch
position is not the other's. In the web player and in the portal of a box the adult
version is no language to choose, on the page or while the title plays, until
the PIN is entered. Every
version in a title's details says whether it is an adult one (`is_adult`), for
apps with their own parental lock.

**Watching.** With **Each language** every version has its own watch position,
as before, and removing one from **Continue watching** removes that one. With
**One per title** a position is kept for the movie, not for one language:
whoever continues in another version is offered the newest position,
**Continue watching** shows the movie once, and removing it removes the movie.
Switching the setting deletes no position; both read what is stored.

**Connections.** Another language is another title, so a viewer who changes the
language is treated like one who starts the next movie. On a line whose
connections are all in use, the new version takes the place of what the same
address played before. On a line with room, the version that was left can count
as a connection for a short while longer, until the panel sees that nobody
reads it; with **One per title** it ends that version a few seconds after the
change where it passes the movie on itself. Nothing that somebody is watching
is ended for it: two viewers of one line who watch the same movie at the same
time count as two, in the same language or not.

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
  title: you add it yourself, as a file (section 4.6) or with a playlist. Once a
  title in the requested language is in the library, the requests change to
  **Available**.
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

Titles in several languages (section 5.5) are listed as the line lists them:
once per title, by its content language, on a line with **One per title**, else
every language. Below such a title stand the languages its page in the web
player offers, its own first ("DE · EN"). For **Bouquets** and **No bouquets**
the panel's setting and the languages of the chosen bouquets count.

---

## 8. Who can do what?

| Role | Library |
|---|---|
| **Owner**, **Admin** | everything |
| **Staff** | by the **Movies & series** right: read, or change too; that includes checking and deleting a title's file and adding or deleting its subtitles. Importing and replacing files takes the **Servers** right. **Requests** depend on the **Requests & reports** right. |
| **Viewer** | sees everything, changes nothing. |

| **Staff** | by the **Movies & series** right: read, or change too; that includes checking and deleting a title's file. Importing and replacing files takes the **Servers** right. The **Watch Folders** card (section 4.7) goes by **Movies & series** alone. **Requests** depend on the **Requests & reports** right. |
| **Viewer** | sees everything, changes nothing. The **Watch Folders** card is not shown: it names directories on your servers. |
| **Reseller** | only **Requests**: make and see their own requests (chapter [The reseller panel](./reseller-panel.md)) |

The panel shows Approve and Decline only to the Owner and Admins.

---

## 9. Frequently asked questions

**A movie is in the library but not in the app.**
Look at the **In the apps** card on the title's page or open the **Player
preview** for that line. Usually the library is in none of the line's bouquets
(section 4.3).

**Can the panel download a missing title for me?**
No. The panel only plays what you bring yourself. Import files on the stream
servers (section 4.6) or a playlist; a request for the title changes to **Available** once
it is in the library.

**A movie does not play.**
Open its page. **Faulty file** means something is wrong with the file on your
server (section 4.6). **Provider off** means the provider is switched off under
**Streams › Providers**; **No longer listed** means the provider took it out of
its playlist. Otherwise look at **Plays from**: if the provider allows only
certain IP addresses, the address of the chosen server must be one of them, and
if all connections of the provider are in use, the movie starts only once one is free.
