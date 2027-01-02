---
description: "Create customer lines in IPTV OS, hand out playlist links and the Xtream Codes login, extend lines and secure them."
---

# Lines

A **line** is a customer account: username and password for IPTV apps, plus the
playlist links, the Xtream Codes login and, if wanted, a MAG box. This chapter
shows how to create lines, hand them out, extend them and secure them, with one
running example, "Sample customer".

In the menu you find everything under **Customers & sales › Lines**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Line** | A customer account with username and password. Works in every app that supports M3U or Xtream Codes. |
| **Test line** | A line from a trial package, with a short runtime. Player apps show it as a trial account. |
| **MAG line** | A line for exactly one MAG box (or a Smart STB device). Instead of username and password, the MAC address counts. Emulators and apps: [Settings › Emulators and older boxes](./settings.md). |
| **Connection** | One stream playing at the same time. **Max connections** limits how many streams a line plays at once. Changing channels is not a second stream: with 1 connection the new channel ends the last one at once, also when a second device in the same home opens it. Another language of a movie counts like the next movie (chapter [Library](./library.md), section 5.5). |
| **Package** | The template for new lines: duration, connections, bouquets, price (see the chapter [Packages](./packages.md)). |

---

## 2. The list

**Customers & sales › Lines** shows all lines. At the top are the buttons
**Test line**, **Activation codes**, **New MAG line** and **New line**.

You can filter by:

- status: **All**, **Due for renewal**, **Active**, **Expired**, **Disabled**
  (with counts). **Due for renewal** shows lines that end within 7 days or ended
  in the last 7, the next one first, each with an **Extend** button; test lines
  and disabled lines are left out. **Not used yet** appears as soon as there are
  activation codes nobody has played,
- type: **All types**, **Line**, **MAG**,
- owner: **All owners**, **Owner (panel)** or a specific reseller,
- **Search…**: username, notes, customer e-mail, MAC address.

The list loads one page at a time; the search, the filters and the sorting cover all
lines. The checkbox in the table's head selects the lines of the page. If the filters
match more, **Select all …** then appears above the table and selects every one of them.

**Views** keeps the filters and the search under a name: choose
**Save this view**, and later open it from the same menu. **Manage views** renames
and deletes. Each account has its own views, up to 12 per list, in the browser
where they were saved.

**Columns** shows and hides columns; your browser remembers the choice, and
**Default columns** brings back the start. A narrow window shows fewer
columns; on a phone every line is a card.

The **Status** of a line is one of:

| Status | Meaning |
|---|---|
| **Active** | The line works. |
| **Not used yet** | An activation code nobody has played yet (section 5). The **Active** filter includes it. |
| **Expired** | The expiry date has passed. |
| **Disabled** | Switched off by you or a reseller. The runtime keeps running. |
| **Paused** | The line itself is active, but an account above it paused its lines (**Pause all lines**) or its unlimited plan is not paid. It plays again once that is lifted. The **Disabled** filter includes it. |
| **Banned** | Banned by the team. Only the team can lift the ban. |

Badges next to the username show more: **MAG**,
**Trial** or, in red, **Shared?**. The last one appears when the line was used
from more IPs or countries in the last 24 hours than the sharing limits in the
settings allow.

A click on a row opens the **Access** dialog (section 4). A click on the meter in
the **Connections** column shows what the line is playing right now (section 8).

---

## 3. The example: a line for "Sample customer"

A new customer wants to watch on two devices for one month. You have a package
"Germany · 1 month" with 2 connections.

### Step 1 – New line

1. **Customers & sales › Lines**, **New line**.
2. **Username**: the panel suggests a free name (a word with digits, e.g.
   `harbor42`). You can overwrite it or get a new one with **Generate**. Letters,
   digits and `_ . @ -` are allowed, at most 64 characters.
3. **Password**: the panel creates a random password with 10 characters.
   4–72 characters are allowed (letters such as `ü` count as two), but no spaces
   and none of `/ ? # &`.
4. **Notes**: e.g. `Sample customer, phone 0123 456789`. Only visible in the panel.

### Step 2 – Choose a package

In the **Package** card choose `Germany · 1 month`. The panel takes the duration,
**Max connections**, trial yes/no and the bouquets from it. As a team member you
can still change everything afterwards.

To set the line up entirely by hand, choose **Custom (no package)**.

### Step 3 – Check the subscription

In the **Subscription** card:

- **Status**: **Active**.
- **Language**: the language of the line.
- **Expiry date**: the line expires at the end of this day (23:59:59).
  Empty = never expires. An existing line keeps its exact time until you
  change the date; the form shows it below the field.
- **Max connections**: `2`. 0 = unlimited.
- **Trial account**: off.
- **Owner**: **Owner (panel)**, a reseller or a customer account. For a
  customer choose **A customer …** and type at least two letters of the e-mail
  or name in the **Customer** field below. If the line belongs to a reseller,
  its playlist links use the reseller's DNS.
- **Movies and series on the stream servers**: leave it on **Automatic**. For
  older set-top boxes there is **A copy for older devices** (chapter
  [Library](./library.md), section 4.6).
- **Content language**: "The language this line gets first when a film or series
  is there in several. Without one, the languages of its bouquets count, then
  the player's." **From the bouquets** is the default. On a line with **One per
  title** the customer can set it too, in the customer area under **Self
  service** (chapter [Library](./library.md), section 5.5).
- **A title in several languages**: **Panel default**, **Each language** or
  **One per title**: whether the line's players list every language of a movie
  as its own entry or the movie once (chapter [Library](./library.md),
  section 5.5).

### Step 4 – Bouquets and adult content

- **Bouquets**: come from the package. Without a bouquet the line sees every
  channel, movie and series. More in the chapter
  [Bouquets & Categories](./bouquets-and-categories.md).
- **Adult channels**:

| Option | Effect |
|---|---|
| **Panel default** | Uses the default from **Settings › General**. |
| **Show** | Adult categories are visible like all others. |
| **Lock with PIN** | The web player and the portal of a box hide adult channels, movies and series until the PIN is entered. **Lock adult categories** in the web player hides them again. Apps use their own parental control. |
| **Hide completely** | Adult channels are removed from playlist, apps and EPG and cannot be played. |

  With **Lock with PIN** you can set a **PIN** of 4–8 digits.
  Empty = the customer picks one in the web player.
- **Ask for the PIN from age**: the age lock for movies and series with an age
  rating. **Off**, or **From 6**, **From 12**, **From 16**, **From 18**. It uses
  the same **PIN** as **Lock with PIN** and needs one: the form does not save
  the lock without it. Where the PIN is asked depends on the player:

  | Player | What happens |
  |---|---|
  | Web player, the panel's portal for set-top boxes | Titles at or above the age are not listed, found or offered as another version until the line's **PIN** is entered: **Unlock titles** above **Movies** and **Series** in the web player (with the number of titles), the yellow key in the portal. **Lock titles** in the web player hides them again; closing the player does too. |
  | Boxes and apps on the portal protocol | They ask for the parental PIN of the box (**Parental PIN of the box**, section 5) before such a title. It is **0000** until you set another one, so set one together with the lock. |
  | Playlists and apps that sign in with the line's login | They cannot ask. They list and play these titles without a PIN, unless **Leave these titles out where no PIN can be asked** is on. An app that asks for the PIN itself says so with `locks=1` in its requests: it gets these titles marked (`age_lock`) instead. |

  **Also titles without an age rating** treats titles whose rating is not known
  like rated ones. That matters after the update to this version: a title that
  was in your library before has no rating until its details are loaded again.
  Under **Movies** and **Series** open **TMDB** and choose **Fetch all metadata
  again**, or select titles and click **Refresh metadata**. While a lock is set, the form says
  how many movies and series have no rating. Films that are VOD streams are not
  in the library and never have one. **Leave these titles out where no PIN can be asked** takes
  the titles out of the playlist and the lists of those apps; a link to such a
  title that an app saved before still plays. The lock is for movies and
  series; channels follow **Adult channels** as before. A movie or series of an
  adult category or library counts as rated above every age, so the lock holds
  it too, also where **Adult channels** is **Show**.
  The customer can change the age lock in the customer area (**Age lock** on
  the line's page); once the line has a PIN, every change there needs it.

### Step 5 – Create

Click **Create**. The panel opens the **Access** dialog straight away, with all
access data for the customer.

If you leave the form of a new or existing line with unsaved changes, also with
**Cancel**, the panel asks "Leave without saving?".

---

## 4. Handing out access data: the "Access" dialog

Open it with a click on the line or with **Access** in the row. It contains:

| Section | Content | For |
|---|---|---|
| **Access text** | The text to pass on to the customer, with **Copy access** and, on devices that have it, **Share**. You write it under **Settings › Playlist & API › Access text**. | A message to the customer. The panel sends nothing itself. |
| **M3U playlist** | The links **M3U Plus** and **M3U**, plus **Download** (saves `<username>.m3u`). | Apps that expect a playlist URL or file. |
| **Enigma2 (Dreambox, Vu+, Gigablue)** | **Install command** and **Bouquet file (userbouquet)**. | The customer runs the command once on the receiver (Telnet / SSH). |
| **More devices** | **Device**, then its **Link** with **Download**, or its **Install command**. | Satellite receivers and older devices, see below. |
| **Xtream Codes login** | **Server URL**, username, password. | Apps with "Xtream Codes" / "XC API". |
| QR code | The M3U Plus link as a QR code. | Scan it with a phone. |

Good to know:

- If the line belongs to a reseller, the links start with the reseller's DNS.
- For the **Viewer** role the dialog shows neither password nor links.
- The **Access text** carries the password. An account that may not read line
  passwords (the **Viewer** role, a reseller without **See line passwords**)
  gets no access text.
- The text comes in the language of the line. A reseller with a text of its
  own gets that one for its lines.
- For very old lines you may see "Password not available". Set a new password
  in the form; the links then appear.

### More devices

"Channel lists for satellite receivers and older devices." Choose the **Device**;
the dialog then shows the **Link** of the list in the format of that device,
**Download** (saves the file under the name the device expects) and one line on how
the list gets onto the device. For an install script it shows the **Install command**
instead, which the customer runs once on the receiver (Telnet / SSH).

| Device | File | `type=` |
|---|---|---|
| **Enigma2, older images (OE 1.6)** | `userbouquet.<server>.tv` | `enigma16` |
| **Enigma2, older images (OE 1.6), install script** | install command | `enigma216_script` |
| **GigaBlue** | `userbouquet.<server>.tv` | `gigablue` |
| **Ariva** | `ariva_<username>.txt` | `ariva` |
| **Fortec, Prifix, Starport** | `Royal.cfg` | `fps` |
| **Geant, Hyper, Qmax, Royal, Starsat, Tiger** | `<username>_list.txt` | `gst` |
| **MediaStar, StarLive 4** | `tvlist.txt` | `mediastar` |
| **Octagon** | `internettv.feed` | `octagon` |
| **Octagon, install script** | install command | `octagon_script` |
| **Revolution, Sunplus** | `network_iptv.cfg` | `revosun` |
| **Spark** | `webtv_usr.xml` | `spark` |
| **StarLive 3, AZclass** | `iptvlist.txt` | `starlivev3` |
| **StarLive 5** | `channel.jason` | `starlivev5` |
| **Zorro** | `iptv.cfg` | `zorro` |
| **Web TV list (name and address on two lines)** | `webtv list.txt` | `webtvlist` |
| **Plain list (address, then name)** | `simple_<username>.txt` | `simple` |

Good to know:

- The link contains the user name and password of the line. The addresses inside
  the file do not while **Stream links in playlists** is one of the encrypted
  choices; with **Legacy (username/password in the link)** they do. The dialog
  says which of the two applies.
- The addresses of the channels inside these files do not expire and are not
  bound to a connection, also with **Encrypted, expiring**: a receiver loads its
  list once and keeps it. They die when the password of the line changes. Movies,
  VOD streams and episodes get the same links as in the M3U playlist, so with
  **Encrypted, expiring** the receiver has to load its list again for them.
- The files for Enigma2 and the install scripts hold channels only. The other
  lists hold what the M3U playlist holds. Add `key=` to a link to narrow a list, with one or more of
  `live`, `movie` and `series`, separated by commas, for example `?key=live`. It
  can only narrow: an unknown word adds nothing.
- While **Allow M3U download (/playlist/… and get.php)** is off, none of these links
  answers; the dialog then says "M3U download is switched off".
- The links of an app that was set up on another panel (`get.php?…&type=…`) go on
  working with the same `type=` values.
- Customers find **More devices** in their customer area on the page of the line,
  under **M3U playlist**, while M3U download is allowed.

### The web player

Customers can also watch in the browser, with the username and password of their
line. Besides live channels, TV guide, movies and series it offers:

- **Continue watching**: the titles begun, at the top of **Movies** and
  **Series**. The positions follow the line to other devices with the web player.
- **Playback speed** for movies, episodes and catch-up, from 0.5× to 2×.
- **Languages of a title**: a movie or series that is there in several languages
  shows them as buttons on its page and, while it plays, under **Audio &
  subtitles**, in one list with the audio tracks of the file (chapter
  [Library](./library.md), section 5.5).
- **Next episode**: at the end of an episode the next one starts after
  10 seconds, also across seasons. **Play now** skips the wait, **Cancel** stops it.
- **More like this** and, when the title has one, **Trailer** (opens YouTube in a
  new tab) on a title's page. Movies and series for adults are never suggested
  next to others, and none while they are locked.
- **From the start** for the programme on air, on channels with catch-up.
- **Channel numbers**: type the number, the channel plays after a moment or with
  Enter. **L** goes back to the last channel.
- **Pause** on a live channel with the space bar or **K**. The play button over the
  picture, or the same key, goes on with what is on air now.
- **Quality** on a live channel that has several: **Automatic** follows the
  connection, or the customer keeps one size. The menu says what plays now.
- **Request a title**: the customer searches in one of the five languages of the
  panel; the language of the player is chosen at first.
- Keys on the keyboard, headset and lock screen: play, pause, next episode or
  channel. **?** or **Keyboard shortcuts** in the menu lists all keys.

When the connection was gone, the player goes on by itself once it is back. A list
that could not be loaded says so and offers **Try again**.

A line whose **Output formats** leave out **Web player** (section 7) reads in the
player: "This line cannot play channels in the web player. Use an app with your
access data."

---

## 5. Special cases: test lines, activation codes and MAG lines

### Test line

For prospects there is the **Test line** button:

1. Choose a **Trial package**. If there is none yet, create a package with the
   **Package type** **Trial package** under **Packages**.
2. Username (starts with `test`) and password are filled in already.
3. **Note**: e.g. name or phone of the prospect. It is shown in the line list.
4. **Create test line**.

The dialog also shows how many test lines of the last 30 days became paying
lines. A test line becomes a paying line as soon as you **extend** it with a
normal package. It also stops being a test line when its end is moved beyond
the trial in any other way: **Extend** by days without a package, or a new
**Expires** date. The tools that delete test lines (**Maintenance › Tools**)
never take such a line.

Resellers have limits: at most **Test lines per day** (default 5) and
**Running at the same time** (default 20). You set the defaults under
**Settings › General**, per reseller group or per account under **Permissions &
Prices**. The team has no limits. Free trials taken in a reseller's storefront
count towards that reseller's numbers; with 0 a day the storefront offers none.

### Activation codes

Activation codes are lines you make in advance, for example to print or to hand
to a shop. Each has its own username and password. The time of the package starts
when the line is **first played**, not when you create it or the customer signs in.

1. **Activation codes** at the top of the list.
2. Choose the **Package**. Trial packages are not offered.
3. **Number**: up to 200 at a time.
4. **Use within (days)**: a code nobody has played by then expires (default 365).
5. **Starts with** (optional) puts the same letters in front of every username,
   **Note** is written on every line, so you find them again with the search.
   The team can also choose the **Owner**.
6. **Create codes**. **Copy all** and **CSV** take the list with you; later,
   **Access** shows each login again.

Until its first use a line is **Not used yet**, and the **Expires** column shows
its time and the day by which it has to be used. It gets no renewal reminder and
is not **Due for renewal**. Extending it adds to its time. If the team enters a
new expiry date, it becomes an ordinary line.

Resellers pay the credits for all codes when they create them, also for those
nobody uses. On an unlimited plan unused codes count as lines. Movies, series and
catch-up start the time just like channels; signing in, loading the channel list
or the TV guide does not.

### MAG line

1. **New MAG line**.
2. Enter the **MAC address** of the box, e.g. `00:1A:79:12:34:56` (on the sticker
   of the box or in the emulator settings).
3. Package and subscription as for a normal line. **Max connections** is fixed
   at 1: a MAG line is one box.
4. **Create**.

Packages whose **Line types** is **Lines** are not offered for a MAG line, and
those for **MAG lines** not for a normal line.

The panel makes up the username and password itself. Instead of playlist links,
the **Access** dialog shows the **Portal URL of this line**. The customer enters
this address as "Portal 1" on the box (Settings › Servers › Portals) or in Smart
STB. The portal URL is the line's secret. **Generate new** gives the line a new
one and signs out every box on the old address.

Under **Devices** you see whether the box is already **bound** or still
**waiting for first sign-in**. **Unbind** releases the binding, e.g. when the
customer has a new box.

Some boxes and portal apps ask for a parental PIN by themselves. It is **0000**
until you set 4 digits under **Parental PIN of the box** (section **Adult
content and age lock** of the form). On a box that offers it, the customer can change the PIN
there too. The box gets a PIN changed in the panel when it starts again. This PIN
is separate from the **PIN** for **Lock with PIN**. The age lock asks for it on
these boxes and apps: with **Ask for the PIN from age** set and no PIN of your
own here, everybody who knows 0000 opens the titles, and the form says so.

Emulators (Stb Emulator for Windows, StbEmu) and apps with a Stalker portal
(TiviMate, Formuler / MYTVOnline and others) use the same portal URL and MAC.
Setup and troubleshooting: section "Emulators and older boxes" in chapter
[Settings](./settings.md) (10.1).

### Turning a line into a MAG line and back

**Actions › Turn into a MAG line…** in the list, or the button of the same name
at the top of the form. The line stays the same line: its package, expiry,
bouquets, owner, customer and history are kept. The window first lists **What
stops working** and how many open sessions end:

- **Turn into a MAG line…** asks for the **MAC address** of the box; a MAC that
  another line has is refused. The user name and the password stop working, and
  with them every playlist and app that uses them. Apps paired with the line are
  signed out, and its allowed apps are cleared: a box is not an app. **Max
  connections** becomes 1: a MAG line is one box.
- **Turn into a line…** removes the box and its binding to the line, its portal
  URL and its parental PIN. The line gets a new user name and a new password,
  which the **Access** dialog shows right after. Its connections are again those
  of its package, and it takes the package's allowed apps.

Nothing is charged and nothing is paid back. The panel refuses where money
would be lost: a line with extra connections cannot become a MAG line, because
a MAG line has one connection; neither can a line while an open order buys extra
connections for it (cancel the order first); and a restream line cannot be
changed at all.

If the line's package is for the other kind only (**Line types** of the
package), the team has to tick **Change the line anyway**. Resellers can change
their own lines only when the package is for **All** line types. The change is
listed in the **Audit Log**.

---

## 6. Extending

1. In the row choose **Actions › Extend** (or select several lines and click
   **Extend** in the bar).
2. Choose:
   - **Package**: the package's duration is added. The line's current package is
     preselected.
   - **Custom days** (team and resellers with an Unlimited plan only):
     1–3660 days.
3. Check **Current expiry** and **New expiry**. Resellers also see the **Cost**
   in credits and the balance afterwards, and with a bigger package the
   **Difference for the time left**.
4. Confirm: "Extended until {date}."

The duration is added to the current expiry date, or to today if the line has
already expired. A line that never expires cannot be extended; when you extend
several lines, it stays unchanged and the result counts it.

Extending with a **package** also applies:

- the package's **Max connections** (plus extra connections bought in the shop),
- the package's **bouquets**, if the package has any (they replace the current
  ones; a line renewed with its own package keeps a choice of some of the
  package's bouquets),
- a test line becomes a normal line.

**A bigger package:** if the new package is worth more per day than the current
one, a reseller pays its price plus the difference for the time the line still
has, so the extra connections are not free until the old expiry. Example: the
line has "Basic" (30 days, 1 connection, 1 credit) for another 15 days and is
extended with "Family" (30 days, 4 connections, 3 credits). Cost: 3 credits
plus (3 − 1) × 15 / 30 = 1 credit, so 4 credits. No difference is charged for
test lines, expired lines, and a shorter package that gives no more connections
or bouquets. **A smaller package** applies at once, and nothing is given back.

**Custom days** only changes the expiry date.

**Who pays?** Resellers pay the package's credits from their balance. If it is
not enough, you see "Not enough credits." The team and resellers with an
Unlimited plan pay nothing. Resellers cannot use trial packages to extend.

### Changing the package without extending

**Actions › Change package…** in the list, or **Change package…** in the card
**Package** of the form. The line gets the connections and bouquets of the new
package at once; its expiry stays. Of the package's line defaults it takes those
it has no value of its own for (chapter [Packages](./packages.md), section 5).
The window shows the price before you
confirm: a bigger package costs resellers the difference for the time left, a
smaller one costs nothing and gives nothing back. Changes by the team are free.
Test lines have no such action: they change the package when they are extended.

### Add-ons on a line

**Actions › Add-ons…** in the list, or **Add-ons…** in the card **Package** of
the form, opens the line's add-ons (what an add-on is: chapter
[Packages](./packages.md), section 7).

- **On this line** lists the add-ons the line has and when each ends.
  **Remove** ends one at once. Its credits come back only if it was paid within
  the **Credit refund window** (**Settings › General**); the window says
  before you confirm whether and how much. After that time nothing is refunded.
  A reseller account without the permission **Delete lines** can remove an
  add-on but gets nothing back, as it gets nothing back for a line.
- **Can be added** lists the add-ons that fit the line's package, each with its
  price a month, the days it is paid for and the credits for those days. Tick
  one or several; below you see when the line ends, the **Cost** and the balance
  afterwards. **Add** takes the credits at once. If they are not enough, nothing
  is added.

A line with add-ons shows their number next to its package in the list.

**Extending:** the line's add-ons are renewed with it for the same time, and
the window shows their price as its own row **Add-ons**. A package of one or
several months costs the add-on's monthly price for each month; other terms are
charged by their days. Under **Renew the add-ons too** you untick an add-on you
do not want to renew: it then ends on the day the line would have ended. If the
credits are not enough for the line and its add-ons together, nothing is
extended. Extending several lines at once renews all their add-ons. An add-on
that is not for the package you extend with cannot be ticked: it ends at once.
One you left out once is listed unticked the next time and is renewed again only
when you tick it.

**Other changes:**

- **Change package…**: an add-on that is not for the new package ends at once;
  its credits come back only within the refund time. The others stay.
- **Deleting the line** ends its add-ons; what they cost within the refund time
  comes back together with the line's own charges.
- **Expiry date set by hand** (the team, in the form or with a mass edit): the
  add-ons get the same end and nobody is charged; the form says so. Without an
  end they stay as long as the line.
- **Another owner**: the add-ons stay on the line. Nothing is charged or
  refunded.
- **Switching the line off** does not stop the add-on's time, as it does not
  stop the line's.
- **A line that gets every channel** (no bouquets of its own any more, for
  example after a change to a package without bouquets) watches everything, so
  its add-ons add nothing. They stay until their end and are not renewed.
- **A renewal by the customer** in the customer area lists the line's add-ons,
  ticked, with their prices. Those that stay ticked are renewed with the line;
  one the customer unticks, or one without a shop price, ends on the day the
  line would have ended, and the customer is told so before paying. See
  [Packages](./packages.md), section 7, "Add-ons in the shop".

---

## 7. Restricting access

The line's form (**Edit**) has the card **Restrict access**. All fields are
optional; empty fields allow everything. They are checked at login, playlist,
API and stream start. The guide file for apps (`xmltv.php` or the guide link in the
playlist) is an exception: only **Allowed IPs / networks** and **Allowed countries**
apply to it, because some apps have it fetched by their own servers.

Under **IP, country and app limits**:

| Field | Effect |
|---|---|
| **Allowed IPs / networks** | One per line, e.g. `203.0.113.7` or `198.51.100.0/24`. Careful: mobile and home connections often change their IP. |
| **Allowed countries** | Countries by IP address. Empty = **Any country**. |
| **Allowed apps (user agent)** | One per line, part of the user agent, case does not matter (e.g. `TiviMate`). Not on MAG lines. |

Each list takes at most 50 entries. A line's own countries win over the panel's
country rule (**Settings › Countries**).

A new line starts with the **Line defaults** of its package: **Allowed
countries**, **Allowed apps (user agent)**, **ISP lock** and **Allow VPN**. The
form fills them in when you choose the package, and you change what this line
should have differently. On an existing line the card names what is still "From
the package, not set on this line itself". As soon as you give the line another
value, it is the line's own and a later change of package leaves it alone
(chapter [Packages](./packages.md), section 5).

Also:

- **ISP lock**: the line only works through the internet provider it is first
  used with. This prevents shared logins across several households. Below it you
  see which provider it is **Locked to**. If the customer changes provider,
  click **Reset**.
- **Allow VPN** (team only): the line is exempt from the VPN / proxy block in
  the settings.

### Delivery

The card **Delivery** in the line's form is for the team only. It holds how the
line is served. A line has these three values from its package, like the access
rules above, until you give it another one.

| Field | Effect |
|---|---|
| **Preferred stream server** | Viewers of the line go to this server when it can serve what they ask for and has room. Otherwise the normal choice applies: a server that is away, full, in maintenance or does not carry the channel never leaves a viewer without a picture. **None: the normal choice** switches it off. |
| **Output formats** | **MPEG-TS**, **HLS** and **Web player**, all ticked at first; at least one stays ticked. |
| **When all connections are in use** | What happens when another viewer wants to play, see below. |

**Output formats** apply to channels and catch-up. Playlists and the player API
only offer what is ticked. A request that names no format gets one that is
ticked; a request for another format is refused with "This line cannot be played
in this format or player." and shows under **Monitor › Refusals** as **output
format not allowed**. The form warns before you lock something out: without
**Web player** the web player in the customer area does not play channels and
catch-up for the line, and without **MPEG-TS** and **HLS** no app gets a picture
and the line has no playlist. MAG lines are not affected: a box always plays on
its portal. Restream lines are not affected either. An app of yours that asks
the panel for a link gets one in a format that is ticked, whatever it asked
for.

> **Web player is no protection.** The web player tells the panel that it is
> the web player; an app can say the same and gets HLS then, and nothing else.
> Untick **Web player** to keep customers out of the player in the customer
> area, not to keep a stream from being copied.

**When all connections are in use:**

| Choice | Effect |
|---|---|
| **Refuse the new one** | The default. Another address is refused until a connection is free. |
| **The new one plays, the oldest ends** | Another address gets in, and the connection that was opened first ends. |
| **The new one plays, the longest-running ends** | Another address gets in, and the address that has been watching longest without a break ends. |
| **One home: another home is refused** | All connections in one home at a time. While somebody watches there, another home is refused, also when connections are free. |
| **One home: another home takes over** | As before, but another home gets in and ends everything the first one plays. |

**What a home is.** An IPv4 address, or an IPv6 /64 network. A device that has
both is one home: the panel learns per line which IPv4 address and which IPv6
network belong together, from the device itself, and forgets it a day after it
last saw them together. Until it knows, an IPv4 and an IPv6 address count as one
home while the line has a connection free, and nobody is refused or ended for
the doubt. What this rule cannot see:

- **Homes that share one address** count as one home: customers of a provider
  that puts many households behind one address (carrier-grade NAT), and everybody
  behind the same VPN server.
- **A phone on mobile data** is another home than the Wi-Fi it left. A viewer
  who goes from Wi-Fi to mobile data gets in as soon as his last connection is
  seen to be quiet: with HLS after about 12 to 25 seconds (longer pieces take
  longer), with MPEG-TS within a few seconds.
- **A VPN** gives a device another address: it is another home while it is on.

Good to know:

- A viewer changes channel as always, with every rule: his new channel takes
  the place of the one he played, it is never refused and never waits, and
  nothing of another viewer ends for it.
- A device that lost its connection to a rule gets none back while the others
  watch, however often it tries. So two devices that open their channel again by
  themselves do not end each other in turns: the second one keeps playing, the
  first one is told "All connections of this line are in use: another device has
  taken this one. It plays here again as soon as the other device stops." When
  the other device stops, or a connection is free, it plays at once. A person
  who goes back to the first device gets the line when that device has not
  tried for 15 minutes; a device that keeps trying by itself never does.
- Nothing ends before the new connection has its place: a player that only
  looks at a link, or whose start fails, ends nobody.
- The rule holds on all stream servers and for channels, movies, series,
  catch-up and recordings. Restream lines have no rule.
- A viewer the rule refuses reads why, or sees the status video **Too many
  devices** when it is on. Under **Refusals** the reasons are **in use in
  another home (One home)** and **connection taken by another device**.
- **Live Connections** and a line's **Connections** window say when a viewer is
  not on the line's preferred server, and why: it is away or takes no viewers,
  it does not carry the channel, or it had no room.

---

## 8. More actions

In the row under **Actions**:

| Action | What it does |
|---|---|
| **Extend** | Section 6. |
| **Change package…** | Another package without extending (section 6). |
| **IP history** | Where the line was used from (apps, playlist, streams): IP address, client, last seen, hits. At the top a summary of the last 24 hours. Below, **Refused lately**: the last 20 refusals of the last 7 days with the reason (e.g. **too many connections**, **wrong password**, **expired**), the IP address and the time. Resellers see it for their own lines. |
| **Watch history** | Which channels, movies and episodes the line watched, when and for how long, newest first. Empty until the team turns on **Record** under **Settings › Data & logs**. Times are exact to about two minutes, and what you play yourself through **View as customer** counts as the line's. Resellers see it for their own lines. |
| **View as customer** | Opens the customer area the way the customer sees it. |
| **Set-top box…** | Only for lines with a set-top box: a message on the screen, reload the portal, restart the box or open a channel (see below). |
| **Fingerprint** (team only) | Shows a text (e.g. the username) for about 30 seconds in the picture of the channel the line is watching. If a restream turns up, the text shows who passes it on. |
| **Delete** | Playlists and running streams stop working immediately. This cannot be undone. |

**Disconnecting running connections:** click the meter in the
**Connections** column, then **Disconnect** at the connection.

**Deactivating and activating:** in the line's **Actions** menu, **Deactivate**
(after a confirmation) or **Activate**, or in the form through **Status**.
Banning: only in the form. When the status,
password or username changes, old sessions and playlists become invalid
immediately. After a rename the customer needs the new name in playlists and
apps.

**Credits on delete:** if you delete a line shortly after creating or extending
it, the reseller gets the credits back. How long that works is set under
**Settings › General**, **Credit refund window** (default 30 minutes,
0 = never). The delete dialog then tells you how many credits go back.

### The set-top box of a line

If a line has a set-top box, **Set-top box…** in the line's **Actions** menu, at
the top of the line's page and next to the box under **Devices** in the line's
form opens one window for everything you can send to it. At the top
it says **The box is on** when the box asked the panel within the last 3
minutes, otherwise **No sign of the box in the last 3 minutes**. Choose under
**What to send**:

| What to send | What happens | Where it works |
|---|---|---|
| **Message on the screen** | A text lies over the picture until the viewer confirms it (see below). | The panel's portal, and boxes and apps that show the messages of the portal protocol. |
| **Reload the portal** | The box loads its portal anew, with the channel lists and settings of now. | The panel's portal and boxes in protocol mode; most apps ignore it. |
| **Restart the box** | The box restarts as if it were switched off and on, after a confirmation. | MAG-compatible boxes, with the panel's portal and in protocol mode. An emulator or app that cannot restart says so or ignores it. |
| **Open a channel** | The box switches to the **Channel** you choose in full screen. Only the line's own channels; adult channels cannot be opened from the panel. | The panel's portal and boxes in protocol mode, which are told the channel's number; most apps ignore it. |

A command waits 15 minutes for the box. A box that is switched on later does
not get it, so a box turned on next week does not restart. A box that is on
asks every one to two minutes. So that nobody can keep a box busy:

- Every command is handed out once, and only one command waits per line at a
  time. Send the next one when the box has taken the first, or withdraw it.
- The same kind of command comes again only after a pause, whoever sends it:
  **Restart the box** after 10 minutes, **Reload the portal** after 2 minutes,
  **Open a channel** after 10 seconds.
- While a message is on the screen, the box gets no command: the viewer reads
  first, then the box restarts.

**Withdraw** next to a waiting command takes it back as long as no box has
taken it.

Under **Sent so far** you see what became of each message and command:

| State | Meaning |
|---|---|
| **Waiting** | The box has not fetched it yet. |
| **Sent** | The box fetched it, with the time and whether the panel's portal or a protocol client did. |
| **Confirmed** | The box said it did it. The panel's portal always says so, other clients not always. |
| **Not online** | No box asked while the command waited. |
| **Too old** | The box said it cannot do this, or it still shows a portal page from before this function: switch it off and on once. |
| **Channel gone** | The channel is no longer in the list of the box (removed from the line since, or locked there). |
| **Withdrawn** | You took it back before a box had taken it. |

Boxes that do not use the panel's portal but their own interface or an app
(protocol mode) do not confirm commands: **Sent** is the last state you will
see, and the window says so.

Each account can send commands to 20,000 lines an hour; every line of a mass
action counts. Entries disappear after 30 days.

Under **The line** the window also has **Deactivate** or **Activate** (to keep a
box from playing) and **Live Connections** (to end what it plays right now).

#### Message on the screen

A message, e.g. "We have changed your package.", lies over the picture until
the viewer confirms it.

1. Under **What to send** choose **Message on the screen**.
2. Enter the **Message**: plain text, up to 500 characters.
3. Under **Wait for the box** choose how long the message is good for (default
   7 days). If the box is not switched on within this time, it expires.
4. **Send**.

The messages of the line stand under **Sent so far** with these states:

| State | Meaning |
|---|---|
| **Pending** | The box has not fetched it yet. |
| **Delivered** | The box fetched it, with the time. The panel does not know whether anyone read it. |
| **Expired** | The box did not come on while the message waited. |

Every message comes once, even if the box starts again afterwards. At most 5
messages can wait for a line, and each account can send 60 messages an hour; a
message to many lines counts as one. Entries disappear after 30 days.

> **Apps with a portal login:** not every app that signs in like a box shows
> messages. It still says **Delivered** once the app has fetched them.

### Many lines at once

Select lines in the list. The bar shows **Activate**, **Deactivate**, **Extend**,
**Restrict access**, **18+**, **Set-top box** and **Delete**; for the team also **Connections**, **Expiry date**,
**Bouquets**, **Content language** and **Owner** (move lines to a reseller). Each action asks first and
ends with **Apply to {n}**. With **Delete**, credits go back within the refund
window, as with a single delete. **Extend** starts with **Each line's own
package**: every line is renewed with the package it has now. You can also choose
one package for all. Extending costs resellers the package credits for
each line, plus the difference for lines that had a smaller package; the dialog
shows the total first. If some lines could not be changed, only those stay
selected: solve the reason and run the action again, the others are not changed
twice.

**Set-top box** sends a message or a command and reaches only lines with a
set-top box. The others are passed over, and the result counts them. The boxes
take a command in turns, ten a second, so that many boxes do not load or
restart in the same moment. For **Open a channel** you choose among the channels
of the first selected line; lines that do not have it are listed as failed.
**Restart the box** asks first and names the number of boxes. A command to
many lines runs in the background; its window has **Withdraw waiting
commands**, which stops it and takes back what no box has taken yet. Boxes that
had taken the command already carry it out.

**Restrict access** sets **Allowed countries**, **Allowed IPs / networks**,
**Allowed apps (user agent)**, **ISP lock** and, for the team, **Allow VPN** for
all selected lines. Every field is on **Leave as is** until you change it. The
window counts how many lines change before you apply (chapter
[Mass edit and tools](./mass-edit-and-tools.md), section 4). For the team the
window also has the group **Delivery**: **Preferred stream server**, **Output
formats** and **When all connections are in use** (section 7).

For even bigger changes there is **Customers & sales › Mass Edit**.

---

## 9. What resellers see differently

Resellers only see their own lines and those of all accounts below them, at any
depth. Also:

- A new line is always made from a **package**. Expiry date, connections,
  trial and owner come from the package and cannot be changed.
- **Bouquets** (new line and **Edit**): resellers see only the bouquets of the
  line's package, all ticked on a new line. They can untick some and tick them
  again, but not add others, and at least one stays ticked. Bouquets you gave the
  line besides stay when a reseller changes its choice. A package without
  bouquets gives no choice.
- Resellers can change: username, password, notes, language, status
  (**Active** / **Disabled**), adult content with PIN, the parental PIN of a box, **Content
  language**, **A title in several languages**, the limits under
  **Restrict access** and the **ISP lock**. The last two only with the
  permission **Change line restrictions**, and a reseller without **See line
  passwords** reads a password only once, when it sets it (chapter
  [Resellers and Credits](./resellers-and-credits.md), section 2).
- The card **Delivery** is for the team: resellers do not see it or its values,
  in the panel and in the API, and cannot change them, also not in a mass edit.
- **Set-top box** (messages and commands) reaches their own lines and those of the accounts below them.
- The form shows the cost and the balance afterwards. If the balance is too low,
  the line cannot be saved.
- Resellers with an Unlimited plan pay nothing and may pick any expiry date.

---

## 10. On-screen messages

Viewers see an on-screen message for a few seconds over the picture of a live
channel: an announcement you write, or a reminder that their line ends. Movies,
series and catch-up show none. Everything is off until you switch it on. You
find the page under **Customers & sales › On-screen messages**; your team needs
the right **Lines & packages**.

### An announcement

1. Click **New announcement** and give it a **Name**; only you and your team
   see it.
2. Write the text, at most 160 characters. **EN**, **TR**, **DE**, **FR** and
   **ES** are the five languages; a bold one has a text. A line sees its own
   language, and without a text in it the panel's language. Latin, Greek and
   Cyrillic letters can be shown, Arabic and Hebrew cannot: the page then names
   the characters. ₺ appears as TL and ẞ as SS; players that draw the message
   themselves show both as you wrote them.
3. Choose the **Position** and check the **Preview**.
4. Set **Start** and **End** if it is for a limited time, how many
   **Times a day per line** it may appear (1 to 24) and its **Duration** (5 to
   30 seconds).
5. Under **Audience** you choose **Packages**, **Bouquets**, **Resellers**,
   **Servers**, **Countries** and **Channels**. Left empty, everybody sees it;
   with several filled in, a line must match all of them.
6. Switch on **Show this announcement** and click **Save**.

Write nothing personal: everybody in the audience sees the same text. In the
list, **State** says whether it is **Running**, **Planned**, **Ended** or
**Off**, and **Viewers** how many lines saw it in the last 90 days, each
counted once a day. The panel keeps only what it needs for "times a day": which
line saw which message today and yesterday. A line counts when it saw at least
three seconds of the message, or half of a shorter one. If you switch an
announcement off or delete it, it also ends where it is on the screen just now;
in the web player it stays to the end of its seconds.

### The renewal reminder

**Remind viewers before their line ends** shows a text once a day on the
**Days before the end** you enter, for example 7, 3 and 1. Leave the text empty
to use the panel's own ("Your subscription ends in 3 days."); in a text of your
own, **{days}** becomes the number of days. The **Renewal address** stands below
it. Viewers type it in, so keep it short.

Customers of a reseller do not see your renewal address: they would renew with
you instead of with the reseller. They see the reminder without an address, or
with the reseller's. **Show this address to resellers' customers too** changes
that for resellers without an address of their own.

Test lines see the reminder only with **Remind test lines too**. Under **No
reminder for** you leave out packages, resellers and single lines. A reseller
with the permission **Own renewal reminder** writes its own text and address for
its own lines. What they wrote is listed for you under **Resellers'
reminders**. Lines without an end date, lines that are not active and
activation codes nobody has used yet are never reminded.

### Show on a line now

**Show on a line now…** is for a look on your own device. Open a live channel
with a line of yours, choose that line and click **Show**. The message appears
within about a minute, also while it is switched off, and is not counted. Leave
the window open: it says when the message was shown, and if it cannot be shown
on this channel or server, why.

### When and where messages appear

- A message comes when a viewer has been on a channel for at least 30 seconds,
  and a line sees two messages at least ten minutes apart. Changing channels is
  not slowed down.
- The web player and the portal for set-top boxes draw the message themselves.
  Apps can do the same with the address `/api/line/cards` (chapter
  [API & WHMCS](./api-and-whmcs.md)).
- For every other app the stream server makes a copy of the channel with the
  message in the picture, for as long as the message lasts. All viewers of the
  channel who are to see it share one copy, and it opens no further connection
  to your provider. At the change into the copy the picture can stand still for
  a moment, usually 0.3 seconds; the sound plays on. Nothing else of the channel
  changes: all sound tracks, subtitles and teletext stay as they are.
- If a copy gets stuck, comes late or the channel's source changes, it ends and
  the viewer is back on the channel, after a pause of the picture of at most
  about half a second, on a connection hardly faster than the channel up to one
  and a half. When a server turns out to be too slow for a channel, the
  panel leaves that channel alone for 15 minutes.
- A copy needs processor time. **Copies at the same time per server** (2 unless
  you change it) is the limit; the copies also count in the limits of the
  server's **Transcoding** card. Without free capacity the message comes later.
  If the server gets busy meanwhile, the copy ends and the channels play on.
- With few copies it takes a while until everybody has seen a message, as each
  copy serves one channel. An example: 1,000 viewers on 300 channels of one
  server, 2 copies, 10 seconds. About half of them have seen it after 20 minutes
  and nearly all after 40. So start an announcement about a maintenance early
  enough, or allow more copies.
- Of some channels no copy can be made: MPEG-2 pictures, H.265 on a server with
  fewer than 8 processor cores, channels with **Direct stream** or
  **Direct source**, and channels whose keyframes are more than 2 seconds apart. For
  MPEG-2 and H.265 there is another way. Switch on **Show it before the channel where no copy
  is possible** and the viewer sees a still picture with the message for about 7
  seconds the next time it starts the channel. Without the switch these viewers
  do not see it. Players that use HLS do not get the still picture.
- Radio channels and restream lines never get messages. A viewer whose player
  is on one of the channel's **Lower qualities** gets it when the player is back
  on the full one.
- Stream servers need the current version and FFmpeg. The page says when some
  cannot show messages.

---

## 11. Frequently asked questions

**The customer cannot sign in.**
Check the status in the list (**Expired**, **Disabled**, **Banned**) and
**Restrict access** in the form: do their IP, country and app match? If the
**ISP lock** is bound to another provider, click **Reset**.

**The customer cannot watch on another device.**
Probably as many streams are already running as **Max connections** allows.
Click the **Connections** column and disconnect old connections, or raise the
number.

**I changed the password, now the app no longer works.**
That is intended: old sessions and playlists become invalid. Give the customer
the new data from **Access**.

**The box no longer signs in after a swap.**
The MAG line is bound to the old box. Open **Access**, under **Devices** click
**Unbind**. The next box then signs in with the new device code.

**A reseller has no package to choose.**
"No packages available. Ask your provider to enable one." There is no enabled
package. Create or enable one under **Customers & sales › Packages**.

**The line shows "Shared?".**
The line was used from more IPs or countries in the last 24 hours than the
sharing limits allow. Look at **IP history** to see where the access comes from.
