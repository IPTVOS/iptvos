---
description: "Change many streams, lines or resellers at once with Mass Edit in IPTV OS, and clean up with one-click tools."
---

# Mass edit and tools

With **Mass Edit** you change many streams, lines or resellers at once: set
filters, select, apply an action. The **Tools** are ready-made clean-up tasks
in one click, e.g. deleting expired lines. The running example: your provider
"Muster-IPTV" moves from `alt.muster-iptv.example` to
`neu.muster-iptv.example`, and every line of the package "Germany · 1 month"
is to get the bouquet "Austria".

In the menu the pages are under **Customers & sales › Mass Edit** and
**Maintenance › Tools**. Both are for the team only, not for resellers.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Mass Edit** | A page with tabs where you select entries by filter and change them together. |
| **Action bar** | The bar with the actions that appears at the bottom as soon as something is selected. The same bar is in the **Live Streams**, **VOD Streams** and **Lines** lists. |
| **Mode** | For bouquets, categories and servers: **Add**, **Remove** or **Replace**. |
| **Job** | A mass edit of more than 1,000 entries. It keeps running in the background, even when you close the window. |
| **Tool** | A fixed maintenance task on **Maintenance › Tools** that shows first how many entries it touches. |

In short:

> **Filter first, then select, then apply. The panel cannot undo any of it.**

---

## 2. The Mass Edit page

At the top it says: "Choose many streams, lines or resellers with filters and
change them at once." Below are five tabs:

| Tab | For | Shown if you may … |
|---|---|---|
| **Streams** | Changing live streams, VOD streams and custom channels | write channels |
| **Lines** | Changing, extending, moving, deleting lines | write lines |
| **Resellers** | Activating, deactivating, giving credits to, deleting resellers | write resellers |
| **Replace URL** | Replacing text in the streams' source addresses | write channels |
| **Check link** | Decoding and checking a stream link | read lines |

Switching tabs drops the selection.

### How to select

The **Streams**, **Lines** and **Resellers** tabs work the same way:

1. Set the filters at the top. The line above shows "{n} match the filters".
2. Click **Select all {n}**. This replaces the current selection with every
   filtered row. You tick or untick single rows in the table.
3. The action bar shows "{n} selected". Pick the action.
4. Actions with settings open a dialog ("Applies to {n} selected entries.").
   Confirm with **Apply to {n}**.

> **Caution:** If you change the filters afterwards, the selection stays. In
> the **Streams** and **Lines** tabs the action also applies to selected rows
> the new filter currently hides. Click **Clear selection** before you start a
> new selection.

The panel reports the result as "{n} done" or "{ok} done, {failed} failed".
Entries that could not be changed are listed with their reason under "{n}
could not be changed". Every entry goes through the same checks as a single
change, including permissions and credits. Only the entries that were certainly not
changed stay selected for another try. When extending, lines that never expire stay
unchanged; the result counts them. If a change broke off, so that the panel cannot
tell whether it was made, the result lists it apart ("Not clear for {n} lines.") and
does not keep it selected: check these before you do it again. If no answer arrives
at all because the connection dropped, **No answer from the panel** opens: the whole
selection is unclear and is cleared.

---

## 3. Streams tab

### Filters

| Filter | Choices |
|---|---|
| Type | **All types**, **Live Streams**, **VOD streams – movies**, **VOD streams – series**, **VOD Streams** (both), **Custom Channels** |
| Category | **All categories** or a category of the chosen type |
| Provider | **All providers**, **Own sources (no provider)** or one provider |
| Status | **All**, **On**, **Disabled** |
| Server | **All servers**, one stream server (the live channels whose server list names it) or **No server**. Only while the 2.0 stream engine runs. |
| Search | **Name contains** and **Source URL contains** |

### Actions

| Action | Effect |
|---|---|
| **Start** | Starts stopped channels, at most 50 at once. |
| **Stop** / **Restart** | With a confirmation. |
| **Set mode** | **Live**, **On demand** or **Stopped** for live channels. See below. |
| **Activate** / **Deactivate** | Lines no longer see deactivated channels. |
| **Categories** | **Add**, **Remove** or **Replace**. The first category is the main one. |
| **Bouquets** | **Add** or **Remove**. This only touches bouquets the channel is in on its own, not the bouquets of its category. |
| **Servers** | "Choose the stream servers of the selected live channels". Only while the 2.0 stream engine runs. See below. |
| **More** | **Provider**, **Title sync**, **Time offset**, **Auto restart**, **Catch-up (TV archive)** (the days to keep; a channel whose recording is off under **Advanced** is left as it is and named), **User agent of the main source**, **Referer of the main source** (empty = the provider's user agent, no referer), **Advanced options** (see below; only while the 2.0 stream engine runs). The last four are only for live channels with a source of their own. |
| **Delete** | Removes the channels for good from every bouquet and category. |

### Servers

**Servers** sets the stream servers of many live channels at once, like the
**Servers** card in the channel editor (chapter [Live Streams](./live-streams.md),
section 5.7). The same button is in the action bar of **Live Streams**.

1. **Change**: **Add**, **Remove** or **Replace**.
2. Tick the servers. With **Replace** you build the same tree as in the
   channel editor: **One source server** or **Several source servers**, and you
   drag a server under another one or use its **…** menu. With **Add** the
   ticked servers come first in their order (drag or **…** menu); with
   **Remove** you only tick.
3. **Apply to {n}**. With no server ticked it says "Tick at least one server."

| Change | Effect |
|---|---|
| **Replace** | "The selected live channels run on exactly this tree: the source server pulls the source, every server below pulls from the one it hangs under." |
| **Add** | "The servers ticked join the end of each channel's list. A channel without a list gets them as its list and runs again." |
| **Remove** | "The servers ticked leave each channel. A channel that would have no server left stays as it is." |

The result: "Servers changed on {changed} channels; {unchanged} were already
so." When some were skipped it adds "{n} left as they are: not live channels,
or no server would be left."

### Set mode

**Set mode** gives all selected live channels one **Mode** (chapter
[Live Streams](./live-streams.md), section 2), with **Live** for all day or
between two times. The same button is in the action bar of **Live Streams**.

Before you apply it the panel counts the channels that change. When a provider
would have more Live channels than connections it says so, for example "42
channels, 10 connections: 32 will wait". Channels that cannot take the mode are
named with the reason: **On demand** for a channel with catch-up or one that is
sent to other platforms, **Live** for a **Direct stream**.

### Advanced options

**More › Advanced options** sets the options of the channel editor's **Advanced**
card for the whole selection: **Delivery**, **Transcoding profile**,
**Lower qualities** with **Lower qualities always ready**, **Start buffer**, **Stream all codecs**, **Allow recording**, **Minute Delay** with **If the recording is
unavailable**, **Restart on FPS drop**, **FPS threshold**, **Low
latency on demand**, **Probe size**, **Generate PTS**, **Native frames**,
**Auto-restart** and **Restart on edit** (chapter
[Live Streams](./live-streams.md), section 5.6). The **Custom channel SID**
belongs to one channel and is not there.

"Every option stays as each channel has it until you change it here": each
field reads **Leave as is** until you choose something else. Only what you
changed is applied.

Below the fields the panel counts before anything is changed: "{n} of {total}
channels will change." and, if so, "{n} have these options already." Channels
that cannot take the change are named with the reason under "{n} cannot take
the change and stay as they are:", for example a VOD stream or custom channel
("Only for live channels with a source of their own.") or a channel without
catch-up when you set a **Minute Delay**. The button reads **Apply to {n}**
with the number of channels that change.

The same rules hold as in the channel editor, for every channel by itself:
**Direct source** and **Direct stream** switch off transcoding, recording and
catch-up, **Direct stream** also the mode **Live**. A channel that already has
everything is left alone and counted ("{n} were like this already.").

A channel that cannot have an option you asked for is not changed at all and is
named with the reason: a transcoding profile or lower qualities for a channel
with **Direct source** or **Direct stream**. A channel somebody else changes while
the mass edit runs is not written over; it is listed as failed with "Somebody
else changed this in the meantime."; run the mass edit for it again.

> **For VOD streams use the VOD Streams page (button at the top of Library › Movies).** The **Streams** tab
> always shows the actions for live channels: **Categories** only offers live
> categories there. The
> action bar on the **VOD Streams** page has the right actions (chapter
> [VOD & custom channels](./vod-and-custom-channels.md)).

---

## 4. Lines tab

### Filters

| Filter | Choices |
|---|---|
| Status | **All**, **Active**, **Expired**, **Disabled**, **Banned** |
| Type | **All types**, **Line**, **MAG** |
| Owner | **All owners**, **Operator** (your own lines) or a reseller |
| Package | **All packages** or one package |
| Expiry | **Any expiry** or **Expires within {n} days** (1, 3, 7, 14, 30). Lines that have already expired are not counted here. |
| Search | Username, notes, customer e-mail and MAG addresses |

### Actions

| Action | Effect |
|---|---|
| **Activate** / **Deactivate** | Deactivating ends running connections at once. |
| **Extend** | With a **Package** or, for the team only, with **Days (no package)**. For the team this costs no credits. |
| **Connections** | Sets **Max connections** (0 = unlimited). |
| **Expiry date** | "Every selected line expires at the end of this day." |
| **Bouquets** | **Add**, **Remove** or **Replace**. |
| **Restrict access** | Countries, addresses, apps, ISP lock and VPN of the lines; for the team also their **Delivery**. See below. |
| **18+** | **Show**, **Lock with PIN** or **Hide completely**. |
| **Content language** | For the team: the language the lines get first when a movie or series is there in several; **From the bouquets** takes a line's own away. |
| **Set-top box** | A message on the screen of the set-top boxes, or a command: reload the portal, restart, open a channel. Lines without a box are passed over and counted; the boxes take a command in turns, ten a second. |
| **Owner** | Moves the lines to a reseller. |
| **Delete** | Removes lines and connections for good. Credits charged within the refund window go back to the account. |

The line actions match those in **Customers & sales › Lines** (chapter
[Lines](./lines.md)). **Connections**, **Expiry date**, **Bouquets** and
**Owner** are for the team only.

### Restrict access

Every field of the window is on **Leave as is**; only what you change is set.

| Field | Choices |
|---|---|
| **Allowed countries** | **Set to…** with the countries, or **Any country**. |
| **Allowed IPs / networks** | **Set to…** with one address or network per line, or **Any address**. |
| **Allowed apps (user agent)** | **Set to…** with one per line, or **Any app**. MAG lines in the selection are left without apps. |
| **ISP lock** | **On**, **Off**, or **Reset the provider**: locked lines forget their provider, and the next use locks them again. |
| **Allow VPN** (team only) | **On** or **Off**. |
| **Preferred stream server** (team only) | A stream server, or **None: the normal choice**. |
| **When all connections are in use** (team only) | One of the five rules (chapter [Lines](./lines.md), section 7). |
| **Output formats** (team only) | **Set to…** with **MPEG-TS**, **HLS** and **Web player**. The window warns when the choice locks out the web player or all apps. |

Under the fields the window counts: "{n} of {total} change." and how many have
all of it already. The button **Apply to {n}** carries the same number. What is
set here counts as set on the line itself: a later change of its package leaves
it alone (chapter [Packages](./packages.md), section 5). Resellers change their
own lines this way.

### Example: bouquet "Austria" for a package

1. **Lines** tab, filter **Package**: "Germany · 1 month", **Status**:
   **Active**.
2. **Select all {n}**.
3. **Bouquets**, mode **Add**, tick "Austria".
4. **Apply to {n}**.

> **Careful with lines without a bouquet:** A line without a bouquet sees
> every channel, movie and series. If you add a bouquet to it, it then sees
> **only that one**. The panel does not warn about this. Check first whether
> the selected lines include some without a bouquet (chapter
> [Bouquets & Categories](./bouquets-and-categories.md), section 4).

---

## 5. Resellers tab

Filters: reseller group (the groups of the listed accounts), status (**Active**,
**Disabled**) and a search by username, e-mail and company.

The bar has its own actions:

| Action | Effect |
|---|---|
| **Activate** / **Deactivate** | Switches the accounts on or off. |
| **Credits {n}** | Gives each account the number from the field next to it (default 10). With a minus you take credits away. A balance never drops below 0; such accounts report "Not enough credits." The credit history shows the note "Mass edit". |
| **Delete** | Only works for accounts without lines and without accounts below them. |

Every action asks first: "This changes {n} accounts." Unlike the other tabs,
it only applies to selected accounts the filter currently shows. More about
credits in the chapter [Resellers & credits](./resellers-and-credits.md).

---

## 6. Replace URL

Here you replace text in your streams' source addresses, e.g. when a provider
moves to a new domain. The example:

1. **Customers & sales › Mass Edit**, tab **Replace URL**.
2. **Find**: `alt.muster-iptv.example`.
3. **Replace with**: `neu.muster-iptv.example`.
4. Narrow it down (optional): provider "Muster-IPTV", type (**Live Streams**
   or **VOD Streams**), category.
5. Switches:
   - **Also backup sources** (default: on): replaces in the backups too. The provider
     filter then goes by the provider of each source, not only the main one.
   - **Ignore upper/lower case**.
   - **Restart running streams**: running streams whose main source changes read
     the new address at once, also when they play a backup right now. Without it
     only a stream that plays a changed address starts again; one on a backup
     that did not change goes on until its main source is tried again.
6. **Preview**. The card "Preview – nothing changed yet" shows "{streams}
   streams, {backups} backup sources" and up to 10 examples with the old and
   the new address.
7. **Replace** and confirm ("Replace in all matching sources?").

Good to know:

- The search text is taken literally, not as a pattern. Every occurrence in
  an address is replaced.
- Custom channels are never changed.
- If you change a field after the preview, run the preview again.
- Undoing only works by hand: the same replacement with the fields swapped.

Other ways to swap the source of one channel or a whole provider are in the
chapter [M3U import & providers](./import-and-providers.md).

---

## 7. Check link

A customer sends you a link from their playlist or a player log, and you want
to know which line and which channel it belongs to:

1. **Check link** tab, paste the link, **Decode**.
2. The panel shows **The link works** or **The link does not work** with the
   reason, e.g. "The password of the line was changed after the link was
   made."
3. Below: **Format** (**Encrypted /play/ link** or **Legacy link
   (username/password)**), the line (a click opens it), the type and the
   **Channel**.

"The link works" only means: password and channel fit. Whether the line is
expired, disabled or banned is not checked here; you see that in the line
itself. If the link belongs to a deleted line, the panel reports "Not found."

---

## 8. Large selections

Up to 1,000 entries the panel handles at once. From 1,001 a **job** starts
with the **Mass edit** window and "{done} of {total}". You can close it with
**Close (keeps running)**; when you come back, the page shows the job again. If
the window is open when the job ends, only the entries still to be done stay
selected; if you close it earlier, the selection is cleared.

- A job holds up to 200,000 entries.
- At most 4 jobs run at the same time in the whole panel.
- **Start** never runs as a job; the limit of 50 channels applies.

---

## 9. Maintenance › Tools

"Maintenance in one click – each tool shows first how much it touches." Every
tool has a badge "{n} affected" and the button **Run**. At 0 the button is
locked; for tools that delete or switch off, it is red. The numbers reload every
30 seconds; those of the tools that delete lines are counted at most once a
minute ("counting…" until the first count is there). A number that could not be
worked out shows as "could not be counted", never as 0, and the tool cannot
run then.

### Before the run: the preview

**Run** does not start the tool yet. It opens a window that lists by name what
the tool touches right now: "Affects these {n}. Run touches only what is listed
here:"

| Tool | The list shows |
|---|---|
| **Restart down channels**, **Restart channels without sound or picture**, **Check problem sources**, **Deactivate duplicate channels** | channels with their category |
| **Delete empty live categories** | categories |
| **Delete expired lines**, **Delete expired test lines**, **Delete test lines**, **Delete lines never used**, **Disconnect expired and blocked lines**, **Reset ISP locks** | lines with their expiry date |
| **Update EPG now** | EPG sources |
| **Lift temporary IP bans** | banned IPs with the reason |

Channels and lines have a link next to them that opens them in a new tab.

The button in the window reads **Run on {n}**. It runs the tool only on what
was listed, and of that only on what is still a target: a line that was
extended in the meantime is not deleted. **Cancel** closes the window without a
run.

- **Restart down channels** and **Restart channels without sound or picture**
  handle at most 50 per run, **Check problem sources** at most 30. If there are more, the window says "One run handles at
  most {n}; run it again for the rest."
- The window lists at most 500 entries. Below that: "… and {n} more (Run covers
  them too)."
- The tools that delete lines take nothing that was not on the list: "Run
  deletes only lines that were on this list when it was made, and only those
  that still qualify." A line that was used, paid for or extended after you
  opened the window stays. A list older than an hour is refused: open the tool
  again.
- **Lift temporary IP bans** always lifts every ban that is in force when it
  runs.
- **Fetch missing TMDB data** cannot list its titles in advance: "This tool
  cannot list in advance what it touches."
- With nothing to do the window says "Nothing to do right now."

### Channels

| Tool | What it does |
|---|---|
| **Restart down channels** | Starts active channels in the mode **Live** that are not running. At most 50 per run; if there are more, run it again. |
| **Restart channels without sound or picture** | Restarts running channels whose picture stands still, or whose sound is missing or silent (the states **Frozen picture** and **No audio** of the channel list). At most 50 per run. |
| **Check problem sources** | Checks the source of channels marked as not working, at most 30 per run. Each check briefly uses a provider connection. |
| **Deactivate duplicate channels** | Streams with the same source as an older stream are deactivated, the oldest stays. This includes VOD streams. |
| **Delete empty live categories** | Deletes live categories without a channel, even if they are in a bouquet. A category with only deactivated channels does not count as empty. |

### Lines

| Tool | What it does |
|---|---|
| **Delete expired lines** | Deletes lines that expired more than N days ago. You choose N next to it: 7, 30 (default), 90, 180 or 365 days. No refund. |
| **Delete expired test lines** | Deletes every expired test line, however long ago. A test line with an order or a billing ID stays. A test line that was extended is a normal line and stays too (see below). |
| **Delete test lines** | Deletes test lines, expired or not: only those made from a trial package whose end was never moved beyond the trial. Lines with an order, credits or a billing ID behind them, imported lines and lines somebody is watching on stay. |
| **Delete lines never used** | Deletes lines created more than N days ago that were never used: no connection, nothing watched, no box or app ever seen. You choose N next to it, 7 days at least. Lines from before this panel began to note the first use (the update to 2.1.0) and imported lines are never taken. Lines with an order, credits or a billing ID behind them stay, and so do lines that start on first use (activation codes). Of a reseller's lines only untouched test lines are taken. |
| **Disconnect expired and blocked lines** | Disconnects lines that are expired, disabled or banned but still connected. |
| **Reset ISP locks** | Lines with an ISP lock bind to the internet provider of their next use again, e.g. after customers changed provider. |

### Library and EPG

| Tool | What it does |
|---|---|
| **Update EPG now** | Loads every active EPG source again, in the background (chapter [EPG & logos](./epg-and-logos.md)). |
| **Fetch missing TMDB data** | Fetches posters, descriptions and cast for titles that lack them. No number; the panel reports "Started – runs in the background." |

### Security

| Tool | What it does |
|---|---|
| **Lift temporary IP bans** | IPs banned for failed logins or too many requests can connect again at once, on the load balancers too. |

Every run is written to the log, with the tool, the number and who ran it. For
the tools that delete lines a log entry "Tools · lines deleted" also
names the lines (the first 200 with ID and username, and how many more).

**What these tools never take.** In doubt a line stays:

- **A test line that was extended is a normal line.** As soon as a test line's
  end moves beyond its trial (**Extend** by days, a new **Expires** date, the
  API), it stops being a test line, with or without a package. It then gets
  expiry reminders like any line, counts as a test that became a paying line in
  the test line dialog, and no longer counts against a reseller's **Running
  test lines**. No tool for test lines touches it.
- **Lines another system sold** (a billing ID, for example from WHMCS) and
  **imported lines** are never taken by **Delete test lines** and **Delete
  lines never used**.
- **Delete lines never used** goes by the first use the panel notes for every
  line since the update to 2.1.0: an address, a stream server that reports the
  line watching, a portal app, an activation code that starts. For lines made
  before that update nobody knows for sure, so they are never taken.

> **Tip:** **Update EPG now** reports "Done" as soon as the run has started. It
> finishes some time later.

### One title per film

The card below the tools groups the titles that are the same movie or series,
by their TMDB number, so that the players can list them once with their
languages (chapter [Library](./library.md), section 5.5). "No title is merged,
moved or deleted, and a run can be undone."

The card shows what a run would do:

| Line | Meaning |
|---|---|
| **Films and series with more than one title** | How many movies and series are there in several titles. |
| **Their titles** | The titles of those. |
| **Titles a run would group** | What is still to do. At 0 **Run** is locked. |
| **Films and series with the same language twice** | "Two titles of one language are usually copies in another quality or cut. Apps that list a film once show one of them: the main version, else the older one. To list both, use Separate on one of them." |
| **Of their titles, language unknown** | Neither the title, its category nor its file names a language. Such a version is chosen by language only through its library. |
| **Titles without a TMDB id (stay alone)** | They are not grouped. Match them with **Fix match…** or use **Same title as…** on the title's page. |

**Run** shows the numbers again and starts with **Run on {n}**. The titles are
grouped in the background, in steps; the card shows **Running**, then **Done**
with the number of titles and of movies and series. What you decided by hand
with **Same title as…** or **Separate** is left alone. Titles of adult
libraries are not grouped.

**Undo** next to a finished run takes it back: "The {n} titles this run grouped
are listed on their own again. What was decided by hand since stays. The titles
are grouped again only by a new run." Titles that were versions before the run
stay versions.

Grouping alone changes nothing a viewer sees: lists, ids, watch positions and
connections stay as they are. The players list a movie once only when
**Settings › General › A title in several languages** or the line says **One
per title**; what changes then is described in chapter
[Library](./library.md), section 5.5.

---

## 10. Who may do what?

| Page | Owner, admin | Staff | Viewer |
|---|---|---|---|
| **Mass Edit** | all tabs | the tabs for whose area (**Channels**, **Lines & packages**, **Resellers**) they have write access; **Check link** with write access to **Lines & packages** | no changes |
| **Tools** | everything | with the **Settings** right: read = see the list, write = run. The tools that delete lines also need write access to **Lines & packages**; without it the tool says "Your account may not edit lines, so it cannot run this tool." | no access |

Resellers have neither page. They do get the line action bar in their own
**Lines** list, for their own lines only and without the team actions
(chapter [The reseller panel](./reseller-panel.md)).

---

## 11. Frequently asked questions

**Can I undo a mass edit?**
No. Deleted streams and lines are gone. Other changes you undo with the
opposite action, e.g. **Remove** instead of **Add**. Every change is in the
audit log.

**Why were more lines changed than the filter shows?**
The selection stays when you switch filters. Clear it with **Clear selection**
before each new selection.

**I ran "Restart down channels", but some are still down.**
Each run starts at most 50 channels. Run it again. If a channel stays down,
check its source (**Check problem sources** or in the channel editor).

**Do resellers get credits back when I delete expired lines?**
Not with the **Delete expired lines** tool. When deleting through the action
bar, only for credits charged within the refund window.

**How do I give every reseller 50 credits?**
**Resellers** tab, **Select all {n}**, enter `50` in the field, **Credits 50**
and confirm.
