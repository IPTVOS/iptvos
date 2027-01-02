---
description: "Move an XUI.one panel to IPTV OS from its database backup: analysis, dry run, import, a later run on the day you switch, and the report."
---

# Moving from XUI.one (Beta)

This chapter shows how you move an XUI.one panel to IPTV OS: its catalog, its
packages, its resellers and its lines. You upload the database backup of the XUI
panel, see what moves and what does not, try it with a dry run, then import it.
On the day you switch, you import a newer backup once more and move the DNS.

The importer is a **beta**. It reads XUI.one backups; backups of the older
Xtream UI / XC panels are not read yet.

You find it under **Settings › Maintenance › Migrate**. Only admins and owners of
the panel can open it.

---

## 1. What moves, in one table

| In XUI | In IPTV OS | Note |
|---|---|---|
| Categories | Categories | A sub-category becomes a category of its own. Categories of the same name and type become one. |
| Providers | Providers | Without a connection limit (the backup does not hold it): set it after the import. |
| EPG sources | EPG sources | A file on the XUI server is not a URL and does not move. |
| Live channels and radio | Live channels | Sources, logo, EPG id, catch-up (at most 30 days), user agent and referer. |
| Movies | Library "XUI Movies" | Its titles keep the links from XUI. |
| Series | Library "XUI Series" | With their episodes. |
| Bouquets | Bouquets | Single movies and series in a bouquet are added by their category. |
| Packages | Packages | Trial packages as trial packages. |
| Resellers | Resellers | The whole tree, at any depth. |
| Reseller groups | Reseller groups | With their permissions and packages. |
| Lines and MAG devices | Lines | Username, password, expiry, connections, bouquets, package. |

What does **not** move: XUI's admin accounts (create team accounts in IPTV OS),
the servers (you choose an IPTV OS server for each XUI server), created channels,
custom FFmpeg commands, subtitle files, movie files on the XUI server's disk,
XUI settings and its own lists. The analysis lists all of it with a count.

The short version:

> **Upload, read the analysis, dry run, import. On the day you switch: a newer
> backup, the import once more, then the DNS.**

---

## 2. Get the backup

XUI writes its backups to `/home/xui/backups` on its main server; a `mysqldump`
of the `xui` database works too. The file may be `.sql` or `.sql.gz` and up to
4 GB.

The backup holds your lines' passwords in plain text. The panel keeps the
uploaded file for 24 hours at most, readable by admins only. **Remove backup**
deletes it at once. The file is read, never run in a database.

---

## 3. Upload and read the analysis

1. **Settings › Maintenance › Migrate**.
2. **Database backup**: choose the file. The upload shows its progress.
3. The panel reads the backup. Nothing is written yet.

The analysis shows one card per part (categories, providers, live channels,
movies, series, bouquets, packages, resellers, lines, devices, servers) with
three numbers:

| Badge | Meaning |
|---|---|
| **… move** | moves as it is |
| **… move partly** | moves, something of it does not (the notes say what) |
| **… do not move** | does not move (the notes say why) |

Below, **Not moved** lists the tables the importer leaves alone.

---

## 4. Choose what to import

The card **Import the catalog** holds the choices.

- **What to import**: Live channels, Movies, Series, Packages, Resellers, Lines
  and MAG devices. Categories and bouquets always come along. You can import the
  parts in separate runs; a later run adds its part to the bouquets of an
  earlier one.
- **Servers**: for each XUI server the stream server its channels run on, or
  **No stream server**. The channels get them as their list of stream servers,
  in XUI's order. The choice appears once this panel has stream servers
  (**Servers**).
- **Channels**: all, only those always on in XUI, or only those on demand.
  This only chooses what is imported.
- **Channels always on in XUI become**: **Live**, as they were, or **On demand**
  when your connections here do not suffice for that. Channels on demand in XUI
  are on demand here; one with catch-up is always Live (chapter
  [Live Streams](./live-streams.md), section 2).
- **Channel ids**: devices and apps save channels under their id. **Keep the XUI
  id where it is free** keeps it unless a channel here has it; **Keep every XUI
  id** imports nothing if a single channel cannot keep its id; **New ids** gives
  all channels new ids (lists saved on devices must be loaded again).

Movies and episodes play from Main after the import. You choose stream servers for
them under **Library › Movies** and **Library › Series** (chapter
[Library](./library.md), section 5.3).

Movies, episodes and channels keep playing under their XUI ids on devices, except
a channel whose XUI id belongs to another channel here.

---

## 5. Dry run, then import

1. **Dry run**: the panel does the whole import and keeps nothing. The result
   says per part what an import would create, join, rename or skip.
2. **Download report** (see section 8) if you want the list behind the numbers.
3. **Import**: confirm. Large panels take a while: the panel hashes the password
   of every line it creates. You can leave the page; the import goes on.

After the import the panel fetches the new EPG sources and looks up the
metadata of the new movies and series.

---

## 6. Lines and resellers

**Lines** keep their username, password, expiry, connections and bouquets, and
their package when it is imported too. No credits are charged. A line of an XUI
reseller belongs to that reseller when it is imported too, else to you. XUI's
admin notes go to the line's team notes. A MAG box binds at its first sign-in.

A MAG line has one box here. If a line has several in XUI, the first one moves;
the analysis names the others (**Show names**), and they are in the report and in
the line's admin notes. Create a MAG line for each box that is still in use. The
same way the panel names the lines whose forced country, forced server, output
restriction or user-agent bypass it does not take over.

A line does not move when its username or its MAC address is taken here, when
none of its bouquets is here (a line without a bouquet would see every channel),
or when the panel takes none of its allowed IPs or user agents.

**Resellers** keep their username, email address, credits, domain (DNS) and notes,
and their place in the tree, at any depth.

**Reseller groups**: XUI's member groups of resellers (`users_groups` with
`is_reseller`) move as reseller groups
(**Settings › Reseller groups**). A group here with the same name is used as it
is; its permissions stay yours. Otherwise the group is created with:

| In XUI | Here |
|---|---|
| `create_sub_resellers` | **Create sub-resellers**; as **Groups of its sub-resellers** the groups XUI's sub-resellers of its accounts are in. |
| `total_allowed_gen_trials` | **Test lines per day**. |
| `delete_users` | **Delete lines**. |
| The packages that name the group (`users_packages.groups`) | **Packages**. If none of them is here (packages not imported), the group may sell **All packages**; the report lists it. |
| – | **Own brand and DNS** on when the group may create sub-resellers or one of its resellers has a DNS in XUI; **API keys** on when it may create sub-resellers. |

Each reseller goes to its XUI group. A reseller whose XUI group is no reseller
group goes to the preset group of its level: top level **Master Reseller**,
then **Reseller**, deeper levels **Subreseller**. The report counts the groups
created and the groups used by name. Check the new groups and the prices
(**Permissions & Prices**) after the import: XUI's prices do not move, a
package costs its own credits until you set a price.

- **Password**: it cannot move (XUI keeps only a hash). A new reseller sets one
  from an invitation you send under **Resellers** (**Send invitation**), or with
  **Forgot password?** at its email address. The import sends no email.
- **Email address**: a reseller without a usable address gets a placeholder
  (`username@xui-import.invalid`). Change it before you send the invitation.
- **Credits** are booked as a grant with the note "XUI import".
- A reseller here with the **same username and email address** is used as it is:
  its XUI lines go to it, no credits are added. With another email address the
  XUI reseller does not move.

---

## 7. A later run: the day you switch

Customers keep renewing in XUI until the DNS points to IPTV OS. So you import
twice: first to prepare and test, then on the day you switch.

1. Take a new backup in XUI.
2. Upload it and run **Import** again with the same choices.
3. Move the DNS.

A later run:

- **adds** what is new in XUI (channels, movies, lines, resellers …);
- **updates lines**: password, expiry, status, connections, bouquets and package,
  where XUI changed them since the previous import;
- **updates resellers**: books the credits XUI added or took since (never below
  zero here), and follows XUI enabling or disabling a reseller;
- **keeps your changes**: a value you changed here and XUI did not stays;
- **deletes nothing**: a line deleted in XUI stays here and is listed in the
  report as no longer in XUI.

Records imported before stay as they are otherwise (a series gets its new
episodes): channels, movies, packages and bouquets you edited here are not
overwritten.

---

## 8. The report

Every result has **Download report**: a CSV file (opens in any spreadsheet).

| Column | Content |
|---|---|
| Section | the part (Lines, Resellers, Live channels …) |
| Result | first the counts as on screen, then per record what happened to it |
| Count | the number, in the count rows |
| XUI id | the record's id in XUI |
| Name | its name or username |
| Detail | e.g. the new channel id, the new name, the email address, the fields a later run changed |

The records listed are the ones worth a look: lines not moved and why, resellers
not moved because their name or address is taken here, renamed providers and packages, channels with a new id, resellers created
(with the address to invite), lines and resellers a later run changed, lines no
longer in XUI. Passwords are never in the report.

Imports (not dry runs) keep their report. **Earlier imports** at the bottom of the
page lists them with date, file and parts; download a report there at any time.

---

## 9. Common questions

**Do my customers have to change anything?**
Usernames, passwords and MAG boxes keep working once the address your customers
use leads to IPTV OS. Lists saved on devices keep working for the channels that
kept their XUI id (section 4).

**I imported a part I did not want.**
The import deletes nothing, and neither does a later run. Delete what you do not
want in the panel as usual.

**A reseller cannot sign in.**
It has no password yet: send the invitation under **Resellers**, or the reseller
uses **Forgot password?**. If its address ends in `@xui-import.invalid`, change it
first.
