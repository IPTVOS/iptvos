---
description: "Add EPG sources in IPTV OS, link channels to the programme guide and assign logos from the logo library."
---

# EPG and Logos

The **EPG** (electronic programme guide, in the panel also "guide") shows your
viewers what is on now and what comes next. **Logos** are the channel pictures
in the apps' channel list. This chapter shows how you add EPG sources, link
channels to the guide and assign logos from the logo library, with one running
example, "DE: Muster Sport 1 HD".

In the menu you find the EPG under **Streams › EPG** and the logo library under
**Settings › Logos**. Per channel you set both in the channel editor (chapter
[Live Streams](./live-streams.md)).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **EPG source** | An XMLTV file (`.xml` or `.xml.gz`) on the internet, or one you upload, the panel reads the programmes of many channels from. |
| **Guide channel** | A channel inside an EPG source, with its own id, e.g. `MusterSport.de`. |
| **EPG channel ID** (tvg-id) | The id of the guide channel that is set on one of your channels. The panel finds that channel's programme through it. |
| **Priority** | Decides which source wins when several sources know the same id. Lower wins. |
| **Time offset** | Shifts the programme of a source or of a single channel. |
| **Logo library** | About 11,000 channel logos your panel serves itself. |

The short version:

> **Add a source, map your channels, done. The apps then fetch the guide on
> their own.**

---

## 2. The EPG page

Under **Streams › EPG** there are three cards at the top:

| Card | Meaning |
|---|---|
| **Live channels with a guide** | How many of your live channels have an EPG channel ID that an enabled source also knows. These channels show a programme in the apps. |
| **Channels with an EPG id** | How many channels have any id at all, including ids from the provider playlist that none of your sources knows. |
| **Guide for players** | The address apps load the guide from (`/xmltv.php?username=…&password=…`). |

If the first number is clearly smaller than the second, many channels carry an
id there is no programme for. **Auto-map channels** helps then (section 4).

Below are your sources with **Priority**, **Data** (how many channels and
programmes the source delivered) and **Status**: when it was last fetched and
how often ("every 12 h"), **Not fetched yet**, or the last error in red with the
age of the guide the source still uses ("Still uses the guide from 3 days ago.").
While an **Import now** you started runs, the row shows **Importing…**.

A source's menu (three dots) has **Import now**, **Edit** and **Delete**.

---

## 3. Adding an EPG source

The example: your channels are German channels and you have the XMLTV URL of a
German guide (a free one, or the one your provider or a paid guide service
gives you).

1. Open **Streams › EPG** and click **Own XMLTV source**.
2. Enter a **Name** and the **XMLTV URL** (credentials in the URL are fine).
3. Leave **Priority** at 100 and **Refresh every** at 12 hours, **Save**.

The first import starts right away in the background. After a short while the
row shows under **Data** how many channels and programmes the source has.

Do you have the guide as a file instead of an address? Choose **File** and pick it.

The fields at a glance:

| Field | Effect |
|---|---|
| **Name** | Just for you, up to 100 characters. |
| **From a URL** / **File** | Where the guide comes from: an address, or a file you upload. |
| **XMLTV URL** | Address of the file, `http://` or `https://`, plain or gzip. |
| **Choose an XMLTV file …** | The file, plain or gzip, up to 256 MB. Other archives (`.xz`, `.zip`) have to be unpacked first. |
| **Priority** | 0 to 1000, default 100 (IPTV OS EPG: 200). Lower wins (section 3.1). |
| **Refresh every** | 1 to 168 hours, default 12. |
| **Time offset** | Shifts every listing of this source, e.g. when the guide is in the wrong time zone. Applies immediately, without a new import. |
| **Enabled** | Off = the source is no longer imported and no longer used for programmes. |

Good to know:

- The panel keeps programmes from 7 days back to 8 days ahead. The apps get
  7 days ahead and, for a channel with catch-up, as many days back as its catch-up
  has, at most 7. For other channels they get the last 12 hours.
- While the guide in use still has programmes ahead, a file that is empty, breaks
  off half way or contains no programmes from now on does not replace it: the old
  one stays, and the status shows the error. A file that is only slightly damaged,
  e.g. without its last line, is used when it reaches as far as the old guide.
  Once the old one has run out, the panel uses whatever it can read.
- What a channel had before the first programme of the new file stays for 7 days,
  so catch-up keeps its guide when the file starts today.
- UTF-8 and the common older encodings (e.g. ISO-8859-1, Windows-1254) are read.
- Times count in the time zone the file gives: as `+0200`, by the usual
  abbreviation, e.g. `CET`, or as a place, e.g. `Europe/Berlin`. A time without a
  zone counts as UTC. If the panel does not know the zone, it reads the times as
  UTC and says so at the source; correct them with **Time offset**.
- Before version 2.0.4 the panel read only the form `+0200` and took every other
  zone for UTC. If you set a **Time offset** against that, the hours now count
  twice. After the next import the source shows a notice: set **Time offset** to
  **None** and check a programme. If you set the offset on single channels, the
  notice says so, and you change it there. The notice goes when you save the source.
- If you change the **XMLTV URL** of an existing source, the panel only fetches
  the new file at the next scheduled refresh. To get it now, choose **Import
  now**.
- The panel keeps an uploaded file and reads it again at every refresh, so the later
  days of a long guide come in by themselves. When its programmes end, the
  source shows an error: open it, choose a new file and save. The new file
  replaces the old one and is imported right away. The file is deleted with the source.
- If an import fails, the panel tries again after an hour. The
  dashboard then reports "EPG source … could not be imported".
- To refresh all sources at once, use **Update EPG now** under **Maintenance ›
  Tools**.

**Delete** removes the source's listings. Your channels keep their EPG channel
ID and use another source if one knows it.

### 3.1 Several sources and the priority

You can add as many sources as you like, e.g. a paid guide with priority 1 and
a free one with 100. When several sources know the same EPG channel ID, the
whole programme of that channel comes from the source with the lowest number.
After its last programme, or when it lists nothing for the channel, the guide
goes on with the next source that knows the ID. Two sources are never mixed over
the same time: a hole between two programmes of the first source stays. With the
same number, the source added first wins.

IPTV OS EPG is added with priority 200, after your own sources: it fills the
channels your sources do not know, goes on where their programmes end and
changes nothing else. If it should come
first, give its source a lower number than your own, e.g. 50. IPTV OS EPG sources
added before 2.0.4 keep their number (100).

### 3.2 Taking the guide from the playlist

If a provider's playlist names a TV guide itself, the **Import M3U** wizard
offers **Add as EPG source** (chapter
[M3U import & providers](./import-and-providers.md)). The new source is called
"Playlist guide · …" and gets the defaults (priority 100, every 12 h).


### 3.3 IPTV OS EPG

IPTV OS EPG provides daily guides by country for panels linked to an IPTV OS
account. You can add your own XMLTV sources without an account.

The **IPTV OS EPG** box on **Streams › EPG** shows what applies:

| The box shows | What it means |
|---|---|
| **Link to your IPTV OS account** | The panel is not linked. The button opens **Settings › IPTV OS account**. |
| **Try free for N days** | The panel is linked and the free trial is open for it. The button starts the trial on this panel after a confirmation; it ends by itself and nothing is charged. If it cannot start, the box says why. |
| **Open IPTV OS store** | The panel is linked but IPTV OS EPG does not run. The text below says why, e.g. that there is no free trial right now. The button opens **Settings › IPTV OS store**. |
| **Free trial: N days left, until …** or **Active** | The module runs. Under **Packs** and **Countries** you add guides. |

Adding a guide: under **Countries** click a country; the source "IPTV OS EPG ·
Germany" is added with priority 200 and a refresh every 12 hours. Under
**Packs**, **Add** next to a pack puts several countries' guides into one
source: **Whole world** is every country, a region such as **Europe** only its
own. A country IPTV OS EPG gets later comes into its pack by itself. A pack is
large: take a region rather than the whole world when your channels are from
one. If a country cannot be read, or its file is damaged, its guide from before
stays while the others are updated. The switch next to the search sorts the countries: **Most channels**,
**A–Z** or **By region**.

The panel fetches the files with an address IPTV OS signs for this panel only;
it is valid for a few hours and never past the end of your trial or
subscription. When the trial or the subscription ends, or the module is moved
to another panel, the box says **IPTV OS EPG stopped updating** and the
sources' **Status** says why: the IPTV OS EPG sources are no longer updated,
the guides already imported stay until their listings run out, and nothing is
deleted. When the module runs again, click **Check again**: the sources are
imported at the next round.

**Try free for N days**, **Open IPTV OS store** and **Check again** are shown to the
panel's owner. **Check again** does the same as **Report
now** in **Settings › IPTV OS account**.

---

## 4. Mapping channels

A channel shows a programme when its **EPG channel ID** matches a guide channel
of an enabled source. The id gets into the channel in three ways.

### 4.1 Automatically for new channels

Under **Settings › General** there is **Link new channels to the guide
automatically** (default: on). After every EPG import and every channel import,
channels **without** an id, and channels whose id none of your sources knows (e.g.
from a provider playlist), get a matching one by name and country. An id you chose
yourself, and an id a source knows, are never changed. A source that is switched
off still counts as knowing its ids.

### 4.2 Many channels at once: Auto-map channels

Provider playlists often bring their own ids, and some of them are wrong. For
that, the EPG page has **Auto-map channels**:

1. Click **Auto-map channels**.
2. Click **Preview**. Nothing changes yet.
3. The panel shows four numbers:

   | Number | Meaning |
   |---|---|
   | **New** | Channels that get an id. |
   | **Corrected (wrong id)** | Channels whose current id is replaced by a better match. |
   | **Already correct** | Stay as they are. |
   | **No match** | No matching guide channel found. |

   Below you see examples: channel, old id (struck through), new id and
   source.
4. If the preview looks right, click **Apply {n} changes**.

How the panel matches:

- It takes the **country prefix** from the channel name ("DE:" or "DE |") and
  the country from the guide id (`MusterSport.de` → de).
- It compares names ignoring case, accents, special characters and quality tags
  such as HD, FHD, SD or RAW. So "DE: Muster Sport 1 HD" matches "Muster Sport 1"
  in the German guide.
- If the channel name has no country, the one of the channel's own id counts
  (`sport1.fr` → fr). After an import the panel never gives such a channel the
  guide of another country.
- UHD and 4K channels stay separate from the HD version.
- If several sources know the channel, the one with the lowest priority wins;
  the next one goes on after its last programme.

> **Note:** An id you chose yourself in the channel editor stays as it is. For ids
> set before 2.0.4 the panel cannot tell who set them: check the examples in the
> preview before you apply. Channels without a name match keep their id.

If an id is missing from its source for once, the channel keeps it. By itself the
panel looks for another guide only when the id is missing for 3 days and in 3
imports.

Mapping does not change the channels' time offset.

### 4.3 One by one in the channel editor

In the channel editor under **EPG** (card **Guide channel**):

1. **Search guide channels…** is already filled with the channel name without
   country prefix and quality tag. The list shows matching guide channels from
   your enabled sources with id and source.
2. Click the right entry. Its id is now in **EPG channel ID**. You can also type
   it by hand; **Remove** clears the field.
3. The **Programme** card shows the next programmes, the current one with
   **Now**. If it says **No listings**, no active source has programmes for this
   id in the next 48 hours.
4. **Save**.

**Time offset** shifts the programme of this channel only, e.g. by +1:00 h for a
+1 channel that uses the original's programme. It adds to the source's time
offset. You can choose −12 h to +12 h, between −2 h and +2 h in steps of 15
minutes. To shift many channels at once, use the bulk action **Time offset** in
the channel list.

**Manage EPG** takes you back to the EPG page.

### 4.4 Finding channels without EPG

In the channel list under **Streams › Live Streams**, the problem filter **No
EPG** shows all channels without an EPG channel ID. The **EPG** column (switch
it on under **Columns**) shows a tick when an id is set.

Note: both only check that an id is set, not whether a source knows it. How
many channels really have a programme is shown by the card **Live channels with
a guide** on the EPG page.

### 4.5 Custom channels

Custom 24/7 channels (**Streams › Custom Channels**) need no mapping: their
programme is created automatically from their schedule. **Auto-map channels**
and **Assign logos** leave them alone.

### 4.6 Suggestions: matches the panel is not sure of

Names in playlists are written in many ways. Where the exact comparison of 4.2
finds nothing, the panel reads the names by a few rules:

- Quality and codec words (HD, FHD, SD, HEVC, H.265, 50 fps and the like) and
  filler words are left out; "one" and "1", "&", "and" and "und" are the same,
  and so are words written together or apart.
- A number belongs to the name: a channel ending in 1 never gets the guide of
  the one ending in 2.
- A country is never crossed: a channel marked "DE" gets no guide of another
  country, and where the name and the channel's own id name two different
  countries, nothing is proposed.
- For US and Canadian local stations the call sign counts (four letters starting
  with K, W or C, as in "WZZQ-DT"). A digit after it names another station:
  "WZZQ-DT2" is not "WZZQ-DT".
- A word before a colon that is no country, language or quality word ("VIP:",
  a provider's own section, a brand) may be part of the name. Without it a match
  is only proposed.
- A name that is only a number ("TV 1", "One") is never applied by these rules:
  too many channels are called so.

A match that differs only in spelling is applied like any other. A match that is
only probable is **not** applied, because a wrong guide is worse than none. It
appears as a suggestion in the **Suggestions** card on the EPG page:

| Reason shown | What it means |
|---|---|
| Another feed | One of the two is a time-shifted (+1) or regional (East, West) version of the other. |
| Only one is UHD | The guide has the channel, but not in the same quality. |
| Call sign | The name contains a station's call sign without marking it as one. |
| No country | The names are the same, but one of them names no country. |
| Only one has a number | The names are the same apart from a number. |
| Only a number | The name is nothing but a number. |
| Without the first word | The names are the same once the word before the colon is left out. |
| Chosen elsewhere | You chose this guide for a channel of the same name in another country, or where only one of the two names a country. |

Each row shows the channel, the proposed guide channel with its source, and what
is **On now** there, so you can compare it with the channel.

- **Accept** links the channel to the proposed guide.
- **Reject** (menu **Actions**) drops the suggestion. The panel does not propose
  this guide for a channel of this name again.
- **Choose another…** (menu **Actions**) opens a search over your guide
  channels; the one you pick becomes the channel's guide and the proposed one is
  rejected.
- Tick several rows to **Accept** or **Reject** them together.
- **Search again** looks through all channels without a guide once more. The
  panel does this by itself after every EPG import and channel import.

What you accept, reject or choose is remembered under the channel's name and
country, and a guide you set in the channel editor (4.3) as well. The country is
the one the name begins with, otherwise the one the channel's own EPG id ends
in, otherwise the one its category's name begins with. When a playlist is
imported again or the same channel comes from another provider, it gets the
guide you chose, and what you rejected is not proposed again. A channel of the
same name from another country, or one where only one of the two names a
country, does not get your choice by itself: it is proposed. The tab **Decisions** lists
what is remembered; **Forget** removes single entries, **Forget all** every one.
Forgetting changes no channel: it only lets the panel propose again.

### 4.7 The guide in several languages

Some guides give a programme's title and description in several languages. By
default the panel keeps the first title of each programme, as before. To keep
more:

1. Under **Settings › General**, choose the languages in **Guide languages**.
   Only these are stored; every language stores the texts of such programmes
   once more, so tick only what your viewers need.
2. Import the guide again (**Import now** in the source's menu, or wait for the
   next import). The setting applies from the next import.
3. Choose **Guide language** for a live category (**Streams › Categories**) or,
   for a single channel, in the channel editor under **EPG**. A channel set to
   **As its category** follows its category.

What a viewer gets: if the line has a content language of its own and the
programme has it among the kept languages, that one; otherwise the channel's,
otherwise the category's, otherwise the guide's first title. Title and
description always come from the same language: a programme without a
description in that language is shown without one. This holds for
`xmltv.php`, the short guide of the apps, set-top boxes, the web player and the
titles of catch-up. A programme that has only one language is shown in that one.

Of one guide file (`xmltv.php`) the panel keeps two versions in lines' own
languages besides the one for everybody. A line with a further language gets the
one for everybody, in the languages of the channels and categories.

### 4.8 A placeholder for channels without a guide

Some apps show an empty row, or hide the channel in their guide, when a channel
has no programme. For a live category you can turn on **Placeholder programme**
(**Streams › Categories**, off by default) and choose blocks of 1 to 6 hours.
Its channels then show a programme with the channel's name wherever the guide
has nothing for them. **Placeholder title** sets another text; `{channel}`
stands for the channel's name.

The blocks begin at midnight in the panel's time zone and are the same every
day; they reach two days ahead. The placeholder is made at the moment an app
asks and is never stored. The
panel's own pages do not show it, and it is not used for recordings or for
**Keep a programme**.

---

## 5. What the apps get

- Every M3U playlist links the guide in its header (`url-tvg`). Apps with an
  Xtream Codes login load it automatically through `xmltv.php`.
- Each line only gets the programme of its own live channels, i.e. the channels
  in its bouquets, and only for channels that have programmes.
- Name and logo in the guide come from your channel, not from the EPG source.
- How far back and ahead the guide goes is in section 3.

---

## 6. Logos

### 6.1 The logo library

Under **Settings › Logos** there is the card **Logo library**. The logos come
from the free collection github.com/tv-logo/tv-logos. Your panel downloads each
logo the first time it is used and then serves it from your own domain. So the
apps of your customers and resellers do not load it from GitHub.

| Display / button | Meaning |
|---|---|
| **Logos in the library** | How many logos the list knows. |
| **Stored on this server** | How many of them are downloaded already and how much space they take. |
| **Update list** | Fetches the current list of the collection. This does not happen automatically. |
| **Download all (≈210 MB)** | Downloads all logos in advance, in the background. You don't need to. |

### 6.2 A logo for one channel

In the channel editor under **Logo & display**:

1. Click **Choose or upload a logo**.
2. At the top are up to 12 **Suggestions for "…"** that fit the channel name. If
   none fits, search under **Search logos…** and narrow it down by country
   (**All countries**).
3. Click a logo, then **Save**.

**Logo URL** then holds an address starting with `/logos/`, with **Hosted by
your panel.** below it. You can also enter any other image address instead. The
panel passes such outside addresses to the apps unchanged. If that server is
down, the logo is missing.

With **Upload your own** in the same window you use a PNG or JPEG of your own.

### 6.3 Logos for many channels: Assign logos

At the top of the **Streams › Live Streams** page:

1. Click **Assign logos**.
2. Choose the mode:

   | Mode | Effect |
   |---|---|
   | **Only missing** (default) | Only channels without a logo get one. |
   | **Replace all** | Channels with an outside logo address (from the provider playlist or entered by hand) also get the library logo when there is a match. |

3. The preview shows how many channels get a logo, with some examples.
4. Click **Assign {n} logos**.

Good to know:

- Logos that already come from the library (`/logos/…`) are not replaced in
  either mode.
- If a channel links a logo straight on GitHub, the panel switches it to the
  copy in your panel, in both modes.
- Matching uses name and country. The country comes from the channel's country
  prefix or, if the name has none, from the prefix of its category (e.g.
  "DE | Sport").

---

## 7. Who may do what?

EPG and logos belong to the **Channels** area. With read access you see
everything; changing things needs write access. **Settings › Logos** and the
setting **Link new channels to the guide automatically** are part of
**Settings**. Resellers don't see the EPG page.

---

## 8. Frequently asked questions

**A channel shows no programme in the app.**
Open the channel and look under **EPG**: if **Programme** says "No listings", no
active source knows the id. Search for the right entry under **Search guide
channels…**. Apps usually reload the guide only a few times a day, so the
change can take a while to show up there.

**The programme is one hour off.**
If the whole source is off, set a **Time offset** on the source. If only one
channel is affected (e.g. a +1 channel), set it on the channel. If the source
already has an offset from before version 2.0.4, remove it (section 3).

**A source shows an error message.**
The guide imported before stays in use while it still has programmes. Check the **XMLTV URL**, e.g. whether your access at the guide provider is
still valid, and then click **Import now**.

**"Auto-map channels" doesn't find a channel.**
Mapping needs a name similar to the one in the guide, ideally with a country
prefix ("DE: …"). Rename the channel or pick the guide channel by hand in the
channel editor.

**I entered an id by hand. Will auto-mapping change it?**
No. An id you chose in the channel editor stays, with the setting for new channels
and with **Auto-map channels**. Only ids set before 2.0.4 cannot be told apart from
imported ones; check the preview before you apply.

**Do I have to press "Download all"?**
No. Each logo is stored the first time it is requested. Downloading in advance
only saves the short wait the first time.
