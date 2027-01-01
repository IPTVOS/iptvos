---
description: "Add a provider in IPTV OS, take over its M3U playlist with Import M3U and later replace single sources."
---

# M3U import & providers

A **provider** is a supplier's line you take channels from: an M3U playlist with
a limited number of connections. This chapter shows how you add a provider, take
over its playlist with **Import M3U** and later replace single sources, with one
running example, "Muster Provider".

In the menu you find providers under **Streams › Providers**, the import under
**Streams › Live Streams › Import M3U**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Provider** | An M3U line you take streams from, with URL and connection limit. |
| **Playlist** | The list of all the provider's entries (channels, movies, episodes), sorted into **groups**. |
| **Group** | A group of the playlist, e.g. "DE \| Sport". The import turns it into a category. |
| **Entry** | A single stream of the playlist. In the panel it becomes a channel's source. |
| **Connection** | A stream open at the provider at the same time. Running channels and checks use connections, downloading the playlist does not. |
| **Duplicate** | An entry that already has a channel (same source, same stream, same EPG id or same name). |

The short version:

> **Add the provider first, then import its playlist. Nothing is imported before
> you confirm.**

---

## 2. Add a provider

1. **Streams › Providers › Add provider**.
2. **Name**: `Muster Provider`.
3. **M3U URL**: the m3u_plus link of your line, e.g.
   `https://provider.example.com/playlist/USER/PASS/m3u_plus` (new style) or
   `https://provider.example.com/get.php?username=…&password=…&type=m3u_plus`
   (legacy). URL and proxy are stored encrypted.
4. **Max connections**: how many streams the line may open at the same time,
   0 = unlimited. Checks count too.
   For an Xtream Codes line the field shows **from the provider** instead: the
   panel reads the limit itself every 5 minutes and subtracts the connections
   the line has open elsewhere.
5. **Enforce the connection limit**: on (recommended). A channel then only
   starts when a connection is free. Otherwise viewers get an error, instead of
   the provider banning your line for too many connections. Movies and episodes
   of the provider count too, whichever server plays them: each viewer takes one
   connection while the title plays.
6. **Enabled**: on. While a provider is disabled, its sources are neither played
   nor checked; its movies and episodes do not play either. Channels go on with
   their backups at other providers; a channel without one does not start.
7. Optional, under **Connection**:
   - **User agent**: **FFmpeg (default)**, **VLC**, **TiviMate**,
     **IPTV Smarters** or **Custom**. Some providers only accept certain
     players. Used for playlist downloads, checks and when the stream servers
     read this provider's sources. A channel's own user agent wins. Running
     channels are not interrupted by a changed user agent; they send it from
     their next connection to the provider on.
   - **Outgoing proxy**: playlist downloads, checks and the ingest go through
     this HTTP proxy, so the provider never sees your server's IP.
8. **Notes** (only visible in the panel), then save.

When you edit a provider the **M3U URL** field stays empty: leave it empty to
keep the current URL. A proxy that is set can be removed with **Remove proxy**. Channels
that are running use a changed proxy from their next connection to the source on.

---

## 3. The provider list

| Column | Content |
|---|---|
| **Name** | With host and badges: **Disabled**, **Proxy**, "… new" (new entries since the last reload that are not imported yet), "… sources gone" (channels whose entry has disappeared from the playlist). |
| **Connections** | Used / allowed connections, below them the channels that hold them right now, or "idle". |
| **Provider account** | For Xtream Codes lines: status, expiry and "… / … live" (connections open on the line in total). Otherwise "plain M3U (no account info)". |
| **Entries** | Number of entries in the playlist and when it was loaded. |
| **Live Streams** | How many channels use this provider. |

On the right: **Browse** (opens the provider page), **Reload playlist**,
**Edit** and, in the menu, **Delete**.

If you delete a provider, its channels keep their source URL but are no longer
linked to it.

---

## 4. Import the playlist

**Streams › Live Streams › Import M3U** takes you through the import in three
steps. Nothing is saved until the last click.

### Step 1 – choose the source

Choose at the top:

- **Provider**: a provider you added, here `Muster Provider`.
- **URL**: a playlist URL without a provider. The server downloads it once; no
  stream is opened.
- **File**: an `.m3u` / `.m3u8` file from your computer, up to 256 MB. It stays
  on the server for an hour, long enough for the review and the import.

Letters that are not in UTF-8 are read as Windows-1252, the encoding of older
Western European playlists.

A group comes from `group-title` or, without it, from an `#EXTGRP` line.
Movies are entries with `/movie/` or `/series/` in the address, with
`tvg-type="movie"` or `"series"`, or whose address ends in `.mkv`, `.mp4`,
`.avi` or `.m4v` (not with `tvg-type="live"`). Everything else, `.ts` included,
is a channel.

Click **Load preview**. A large playlist can take several minutes. Afterwards
the panel shows notes where needed:

- entries that were left out (lines that are too long, addresses that are not a
  stream),
- "Categories, bouquets and adult flags from your last import of this provider
  were applied to … groups" when you import again,
- **The playlist names a TV guide**: with **Add as EPG source** the imported
  channels get their programme straight away.

### Step 2 – decide per group

All groups of the playlist are on the left, the group you picked is on the
right.

**The group list**

- One tick per group: imported or not. **Select all** and **Clear selection**
  act on the groups shown; **only selected** hides the rest.
- Under the group name are the category and the bouquet. **Green** = found
  (existing category, bouquet recognized by the name or from the last import),
  **amber** = new category or bouquet not recognized.
- **Show groups** filters by **Bouquet not recognized**, **Bouquet recognized**,
  **New category** or **Existing category**.
- **Bouquet for unrecognized groups**: groups whose name gives no bouquet go
  into this bouquet. The default is `Others`; empty = no bouquet. Adult groups
  never go there.

Groups with adult content (e.g. "XXX", "Adult" or "18+" in the name) start
unticked and are marked **18+**.

**The chosen group**

In the example, "DE | Sport":

| Field | Effect |
|---|---|
| **Import** | The same as the tick on the left. |
| **Into category** | **New category** or an existing one. If a category with the same name exists, it is preselected, so importing again lands in the same category. |
| **Category name** and **Type** | For a new category: name (suggested: the group name) and **TV channel** or **Movie (VOD)**. |
| **Add to bouquets** | Existing bouquets. The panel suggests fitting ones by the group name, e.g. `Germany`. |
| **New bouquet** | Creates a bouquet during the import. For groups with a prefix ("DE \| …") a suggestion is shown next to it. |
| **Import as series** | Only for VOD groups with episodes: episodes go to the series library, grouped into series and seasons. Entries without an episode marker stay VOD streams. |
| **Adult content (18+)** | The category gets the adult flag. |
| **Own delivery settings** | Only for TV channels. Off: the defaults from step 3 apply. On: own settings for this group. |

At the bottom of the group are its **Channels**, with the filters **All**,
**New**, **Duplicates** and **Changed**:

- Tick or untick new channels one by one (**New channels: Select all / Clear
  selection**).
- With the pencil (**Edit channel**) you change a channel's name, logo URL,
  EPG id (tvg-id) and category before the import. **Reset** undoes that.

**Bouquet per prefix** in the bottom bar gives all selected groups with the
same prefix one shared new bouquet.

### Duplicates

When an entry already has a channel, the column **Existing channel** shows it,
with the reason: **same source**, **same stream** (the same stream of the
provider under a new address, typically after a new host or new credentials),
**same EPG id** or **same name**.

For each duplicate you choose:

| Action | What happens |
|---|---|
| **Skip** | Nothing. The existing channel stays as it is. |
| **Update existing** | The existing channel gets the source from the playlist, and its logo when the playlist names one. An empty EPG id is filled. Everything else stays: name, category, bouquets, stream servers, catch-up, an EPG id it has, and its backups. An EPG id you chose yourself stays even when the import replaces EPG ids. You change the name or the EPG id by editing the entry here. |
| **Add as backup source** | Only for live channels. The existing channel keeps everything and gets the entry as its next backup, up to 10. A source it already has is left out. |
| **Add as new** | A second channel is created. |

Without your own choice, **Per match** applies: same source → skip, any other
match → update. For a whole group you switch under **Duplicates**: **Skip all**,
**Update all existing channels**, **Add all as backup sources** or **Add all as
new channels**. Each existing channel is updated at most once per import.

**Add all as backup sources** gives a channel the entries of one country only:
when "DE: Newsline" and "UK: Newsline" both match the channel "Newsline", the
first one is added and the other is left out. The bottom bar says how many were.
Open an entry and choose **Add as backup source** to add it anyway.

> **Tip:** if your provider changed its host or credentials, import the
> playlist again and let the duplicates update. Your channels keep their ID,
> categories, bouquets, servers and catch-up; only the source changes.

### Step 3 – defaults and start

The bottom bar keeps count: groups, new channels, updates, skipped duplicates,
new categories and bouquets. Click **Import … channels**.

When the import updates existing live channels, the dialog first asks what they
take over besides their source. All three switches are off, so the channels
keep what they have:

- **Give them the servers chosen below**
- **Give them the catch-up chosen for their group**: also when it is **Off**
- **Replace their EPG ids with the playlist's**: also ids you picked yourself

Then you set the delivery of the new channels:

| Field | Effect |
|---|---|
| **Stream servers** | The servers the new channels run on, at least one when the import creates live channels. Appears once there is more than one server to choose from. Movies and episodes play from the servers you tick, too; if the playlist has only those, you may tick none: they then play from Main. If none of the ticked servers can take a viewer, Main passes the title on. The chosen server opens the connection to the provider: if the provider allows only certain IP addresses, that server's address must be one of them. Titles that already exist keep their servers when you tick none. |
| **Catch-up (TV archive)** | **Off**, 1–30 days or **As in the playlist** (when the playlist gives catch-up). Every recording keeps a provider connection busy. Every channel starts with its first viewer, a channel with catch-up runs all the time (chapter [Live Streams](./live-streams.md), section 2). |
| **Series library** | When groups are imported as series. If there is none yet, the import creates one. |
| **Content language of new movie and series categories** | Only when movies or series are imported. The language in which posters and descriptions come from TMDB. **Automatic (from the name)**: each group's language tag (`DE Movies` → Deutsch, `TR Filmler` → Türkçe), else **Settings › Default content language**. Existing categories keep theirs. |

Groups with **Own delivery settings** keep their own settings. Everything can be
changed later per channel or with Mass Edit.

**Start import**. At the end the panel shows how many channels were created,
updated and skipped and which categories and bouquets are new. From there you go
to **Live Streams**, **VOD Streams** or, with **Import more**, back to the
start.

---

## 5. The provider page

A click on a provider (or **Browse**) opens its page. At the top are
**Sync titles now** and **Reload playlist**.

### Overview

- Tiles: **Connections**, **Entries**, **Live Streams**, **Playlist loaded**
  (with "Limit enforced" or not).
- **Provider account** (Xtream Codes lines only): status, expiry,
  **Connections at the provider** ("… by this panel") and when it was last
  checked. The panel checks this every 5 minutes without using a stream
  connection; **Check now** checks at once. Warnings such as "expires within 7
  days" or "all connections in use" are listed below.
- **… sources gone from the provider**: channels whose entry no longer appears
  in the playlist. Nothing is deleted; replace the source (see below) or check
  the channel. A playlist without entries counts as a failed download; if less
  than half of the known links are in it, only those that are missing from the
  next download as well count. **Remove these channels** deletes the listed
  channels after a confirmation.
- **Last reload**: what changed since the previous playlist: **new**, **gone**,
  **renamed**, **URL changed**. A click shows the names. **Show unused entries**
  filters the list to new entries.

### Automatic additions

With **Add new entries** on, the panel looks once a day for channels, movies
and episodes that are new in the playlist and adds them.

- Only groups you have imported something from are followed. A new entry goes
  into the category most of its group is in **now**, with the same servers,
  catch-up and title sync. If you moved or renamed the category, that counts.
- Only entries that appear after you turned it on are added. What you leave out
  of an import or delete later does not come back.
- A new entry whose name or guide ID a channel or film already has, such as
  another quality of the same channel, is not added. The card says how many there
  were; import them yourself if you want them.
- **Ask me above** (default 200): if more entries are new at once, none is
  added. The card shows how many are waiting: **Add all …** adds them, **Leave
  them out** drops them for good. Entries that came after the question are looked at
  in the next check. You also get a notification.
- **New groups in the playlist** lists groups you have not imported yet. Import
  a group once and its new entries are added from then on.
- Nothing is ever removed automatically. Channels whose entry is gone are listed
  under "… sources gone from the provider".

**Check now** looks at once. If a check fails, it is tried again every hour.

### The entries

The table shows all entries of the playlist. You filter by search, group and
**All**, **Not used**, **In use** or **Same name** (a channel has the same name
but uses another source).

For each entry:

- **Check**: opens the stream briefly and shows video, audio and bitrate. Checks
  run one at a time with a short pause, and only while the provider has a free
  connection, so your line is not banned for too many connections.
- **Add as new channel**: choose name and categories, then
  **Add channel**.
- **Replace a channel's source**: see the next section.

**Several at once:** tick the entries (also across pages and groups), then
**Add N as channels** in the bar at the bottom. Choose the **Category** (the
same as their provider group, created when missing; an existing one; or a new
one), the **Bouquets** that get it, the **Stream servers**, optionally
**Title sync**. Entries whose source is a channel
already are skipped; films go into the library, as with the import.

### Replace a channel's source

"Muster Sport 1 HD" has failed and the provider has the channel under a new
address:

1. Find the entry on the provider page, e.g. with the filter **Same name**.
2. **Replace a channel's source**.
3. **Check now**: the check opens exactly one connection for a few seconds. If
   it fails you can still use the entry, but it will probably not play.
4. **Channel**: with the same name the channel is already chosen, otherwise
   search for it.
5. Optional: **Take the provider's logo**.
6. **Switch running channel now**: on = a running channel reads the new source
   at once, also when it plays a backup right now (a short stall). Off = a
   channel on a backup stays there until its main source is tried again, at most
   5 minutes later. A channel that was playing the old source starts again with
   the new one in both cases.
7. **Replace source**.

The channel keeps its name, categories, bouquets and ID. The user agent and the
referer of the old source go; the new one brings what its playlist names. The
channel's address in your viewers' apps stays the same.

You can do the same from the channel list with **Replace source from
providers…** and in the channel editor with **Pick from providers**; there you
can also add the entry as a backup.

---

## 6. Frequently asked questions

**Does the import use my provider's connections?**
No. Downloading the playlist opens no stream. Only running channels and checks
cost connections.

**I import the same playlist again. Do I get duplicate channels?**
Not unless you want them. Entries with the same source are skipped, other
matches are updated. When you import from a provider, the panel also applies
your choices from the last import of that provider (categories, bouquets, 18+).

**My provider renamed channels.**
Turn on **Keep the name in sync with the provider** in the channels (chapter
[Live Streams](./live-streams.md)). The panel then syncs the names regularly
(hourly by default); **Sync titles now** on the provider page does it at once.
It costs one playlist download, never a stream connection.

**Why does the provider page say "sources gone"?**
The provider took entries out of its playlist. Your channels stay, but probably
no longer start. Replace their source or give them a backup.

**Viewers get an error although the channel works.**
Look at **Connections**. When all are in use and the limit is enforced, no
further channel starts. Spread channels over a second provider with backups.
