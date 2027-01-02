---
description: "Back up your IPTV OS panel with your own passphrase, keep automatic backups, restore on a new server, and install updates for the panel and the stream agent."
---

# Backups and Updates

Under **Maintenance › Backups** you make backups of your panel, encrypted with a
passphrase of your own, and set up automatic backups. Under **Maintenance ›
Updates** you look for new versions and install them. Under **What's new** (at
the foot of the menu on the left) you read what changed with each version.

Only the **Owner** sees both pages.

The running example: before a big change you make a backup by hand and download
it. A new version is out, and you install it from the panel. Later you move the
panel to a bigger server with that backup.

Everything stays on your server: the panel needs no account with IPTV OS and
sends nothing to IPTV OS. The only thing it fetches is the public release
channel, to see whether a new version is out.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Backup** | One encrypted file with everything needed to bring your panel back: the database, the settings and keys, the stored files. |
| **Passphrase** | Your secret that encrypts every backup. Without it a backup cannot be restored. |
| **Automatic backups** | Backups the panel makes by itself, daily or weekly. |
| **Restore** | Bring a backup back on a server: on a new one with the installer, or on the same one with `iptvos restore`. |
| **Update** | A new version of IPTV OS for the panel and the stream agent. |
| **Release channel** | Which versions your server gets: **Stable** or **Beta** (new versions first). |

The short version:

> **Set a passphrase, switch on automatic backups and download a backup now and
> then. Keep the passphrase apart from the backups.**

---

## 2. Backups

Open **Maintenance › Backups**.

### 2.1 What a backup holds

- the panel's **database**: lines, packages, channels, bouquets, resellers,
  settings, tickets and so on;
- the **settings and keys** needed to restore it, e.g. the key that protects the
  stored passwords and the 2FA secrets. Without it a restored database would be
  of little use;
- the panel's **stored files**, e.g. uploaded files.

The backups lie on the server under `/var/lib/iptvos/core/backups`. A backup on
the same server does not help when the server is lost: let the panel copy every
backup to a [second place](#second-place), or **download** one regularly and keep
it somewhere else.

### 2.2 Set the passphrase

In the card **Backup settings**, enter a **Passphrase** (at least 12
characters) and click **Save**. From then on the card shows "A passphrase is
set." With **Change passphrase** you set a new one; it applies to backups made
from then on. Backups made before still need the passphrase they were made with.

> **Caution:** IPTV OS cannot open a backup without its passphrase, and there is
> no way to recover it. Write it down and keep it apart from the backups, e.g.
> in your password manager.

There is no backup without a passphrase: **Back up now** and the automatic
backups need it first.

### 2.3 Automatic backups

In the same card:

| Field | What it means |
|---|---|
| **Automatic backups** | **Off**, **Daily** or **Weekly (Sundays)** |
| **Time** | when the backup runs, in the panel's time zone |
| **Keep** | how many automatic backups are kept (1–60). When there are more, the oldest automatic ones are deleted. |

Click **Save**. Backups you made with **Back up now** are not counted and stay
until you delete them.

The time zone is the one under **Settings › General**. After you change the
schedule or the time, the first backup runs at the next chosen time. If the panel
was not running then, it makes the backup as soon as it runs again. If the clock
change skips the hour, the backup runs right after it.

When an automatic backup fails, the panel tries again every 15 minutes in the
first hour and then once an hour. While the last backup is a failed one, the
**Dashboard** shows it with a short reason; the owner reads the full message
there. The channels under **Settings › Notifications** that get server problems
are told with the short reason, also when it works again.

A backup never fills the disk the database is on: as much stays free as the database
holds, at least 256 MB and at most 1 GB. When there is less room, the oldest
automatic backups are deleted first, but only if that is enough; the newest one and
those you made with **Back up now** stay. Otherwise the backup stops with an error
that names the folder.

### 2.4 Second place {#second-place}

In the card **Second place** you choose where the panel copies every new backup:

| **Copy backups to** | What you enter |
|---|---|
| **SFTP server** | **Server**, **Port**, **User name** and a **Password** or a **Private key** (without a passphrase) |
| **S3 storage** | **Address** (without the bucket, e.g. `https://s3.example.com`), **Bucket**, **Region**, **Access key** and **Secret key** |

**Folder** is the folder there; the panel creates it. **Keep there** is how many
automatic backups stay there (1–365), apart from **Keep** on this server.

**Test and save** writes a small file there and deletes it again. Only when both
work are the settings saved, and the newest backup is copied right away.

With an SFTP server the panel first shows the key of the server and asks **Is this
your server?** Compare the fingerprint with the one from your provider or the
server's console. The password is sent only after you accept the key. If the server
shows another key later, nothing is copied until you accept the new one:
click **Test and save** again.

The copies are encrypted with the passphrase like the backups on this server. In
the table, **Second place** shows which backups were copied. The panel adds its own
code to the file names there, so several panels can use the same folder.

- When a copy fails, the panel tries again every 15 minutes in the first hour and
  then once an hour. The card says what went wrong, **Dashboard** and notifications
  report it, and **Try again now** starts at once. Backups made meanwhile are copied
  too, as long as they are still on this server.
- The panel deletes only files there that it copied itself. Backups made with **Back
  up now**, and all copies when you change the place, stay until you delete them there.
- A panel restored from a backup copies its new backups to the same place, but never
  deletes the older copies. If you restore one only as a test, choose **Nowhere** in it.

To restore, copy the file from the second place to the new server (section 2.6).

### 2.5 Back up now, download, delete

**Back up now** (top right) makes a backup at once.

The table lists the backups on the server:

| Column | Content |
|---|---|
| **Backup** | the file name |
| **Type** | **Automatic** or **Manual** |
| **Created** | when it was made |
| **Size** | the file's size |

Per row:

- **Download** saves the backup file on your computer. It stays encrypted; you
  need the passphrase to restore it.
- **Delete** removes the backup from the server.

In the example you click **Back up now** before the big change and then
**Download**.

#### Test the restore {#test-restore}

A backup is worth something only if it can be restored. **Test restore** in a
backup's **Actions** menu tries it: the panel opens the file with the passphrase set
now, restores it into a separate, empty database on this server, counts accounts,
lines, channels and files, and deletes everything there again. Your panel keeps
running and nothing in it changes. The result stands above the list.

With **Test the restore once a week** under **Backup settings** the panel does this
by itself after an automatic backup. When that test fails, the **Dashboard** and the
notifications report it, and the panel tests the next automatic backup again.

- The test needs as much free disk space as the database takes, a quarter more, and
  what a backup leaves free (section 2.3). While it runs, no backup is made.
- It tests the file on this server, not its copy in the second place, and not whether
  you still know the passphrase: keep that written down.
- "The passphrase set now does not open it" for an old backup: it needs the passphrase
  it was made with. Newer ones can still be fine.

### 2.6 Restore on a new server

The box **Restore on a new server** on the page says how: copy the backup file
to the new server and install with `--restore`:

```sh
curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup-file
```

The installer asks for the passphrase, installs the panel and brings back the
database, the settings and keys and the stored files. You sign in with your
previous accounts. Details are in [Installation](./installation.md).

Moving a running panel with its load balancers to another server? Use
**Maintenance › Move Main** instead: it makes this backup for you and hands
the load balancers over ([Moving Main to another server](./moving-main.md)).

On a server that already runs the panel, `sudo iptvos restore FILE` puts a
backup back. Because it replaces the current database, it refuses a database
that already holds panel data unless you add `--force`: everything changed
since the backup is gone afterwards, and everyone has to sign in again. The
current panel is kept until the restored one answers: if a step fails or the
restored panel does not start, the server puts it back, starts it and names the
step. While both databases exist, the disk needs room for both.

> **Caution:** If you only want single things back (e.g. lines deleted by
> mistake), first check in the [audit log](./team-and-account.md) what exactly
> was changed. A restore always brings back the whole panel.

### 2.7 The dump before every update

Before every update the server also keeps a plain copy of the database
(`/var/lib/iptvos/backups`, the last two). It is not encrypted and only `root`
can read it. It is meant for the case that an update goes wrong. It leaves the
same room free as a backup and makes room the same way (section 2.3): the older
copy goes first, then old automatic backups.

---

## 3. Updates

Open **Maintenance › Updates**. At the top the page says whether the panel is
**Up to date** ("{v} is the newest version on the {channel} channel") or which
version is available. Below it: the **Installed version** (with the package),
the **Release channel**, the **Last check** and the **Next automatic check**.

### 3.1 Look for updates

The panel reads the public release channel you chose (stable or beta) every 2 hours
(the first time about a minute after the panel starts) and when you click **Check for
updates**. It sends nothing else. After a click the page says what it found ("No newer
version on the {channel} channel." or "Version {v} is available"); a newer version also
shows on the dashboard until it is installed.

If the check fails, the page says "The check of the {channel} channel failed" with the
reason and a **Try again** button. Usually the server does not reach the internet; the
panel also tries again at the next automatic check.

While an update runs, the page shows its steps (download, signature check, backup,
install, restart and check) and the server's output as it comes, like a terminal; every
other page shows a strip with the step.

### 3.2 Install an update

When a new version is available:

1. If you like, make a backup first (section 2.5).
2. Click **Update now** and confirm.
3. The page shows "Updating…". At the end it says **Update finished** or
   **Update failed**.

A finished update stays on the page for two minutes after it ended. Then the
page is back to its normal state, and the update is one line, for example
"2.1.0 installed 5 min. ago", with **Show log** for what the server did. A
failed update stays on the page until you click **Dismiss**; then it is one
line as well. Your browser remembers the dismissal.

What happens on the server:

- The new version is downloaded and its signature checked against IPTV OS's
  signing key. A package that is not signed or was changed is refused.
- The database is copied first (section 2.7).
- The panel restarts with the new version, which takes a moment. If the new
  panel does not start, the server switches back to the previous version. While the
  new panel still changes its database, the server waits, for at most two hours.
- If the update is cut off, for example because the server restarts, the page
  says "The update to {v} was interrupted": click **Finish the update**. When the
  page offers the update again instead, start it again: it finishes what was left.
  If the new panel does not start then, the server switches back to the previous
  version as in any update. After an hour without a sign of life the page shows
  the interrupted update as failed.
- The **stream agent** takes over without dropping viewers: the running agent
  hands its connections to the new program.
- Then the **load balancers** follow, one after the other: each one's agent
  updates itself to the new version and hands its viewers over, so they stay
  connected. The terminal continues with one line per load balancer
  ("==> Load balancer LB Frankfurt: agent updated to 2.1.0", or "skipped:" with
  the reason). One that is away, whose update would interrupt playback or fails
  keeps its version and shows **Update needed** on the **Servers** page; it never
  takes the panel back. Below the terminal: "3 of 4 servers are on 2.1.0", the
  others with their state, and the switch **Update load balancers after the
  panel** (on by default). Chapter [Servers](./servers.md), section 10.

On the server you can do the same with `sudo iptvos update`. `sudo iptvos update
--check` only shows whether a newer version is available.

### 3.3 Release channel

After 2.0.0, new versions go to the Beta channel first and are released as stable
in a separate step. On the page **Updates** you choose the **Release channel**:

| Channel | Meaning |
|---|---|
| **Stable** | production releases, starting with 2.0.0 |
| **Beta** | new versions first, may still change |

Switching the channel applies to the next check. A server is never moved back to
an older version: if you switch from Beta to Stable while your panel runs a
newer version than Stable offers, it stays on its version until Stable offers
something newer.

On the server: `sudo iptvos update --channel beta`.

---

## 4. What's new

**What's new** sits at the foot of the menu on the left, below the sections, with the
installed version beside it. When the menu is collapsed to icons, the icon
shows the name when you point at it. The page says: "Changes of every version and
what comes next. Installed: {v}". The version number in the footer of every page
leads here as well.

| Tab | Content |
|---|---|
| **Changelog** | what changed with each version |
| **Roadmap** | what is planned next |

Every team account sees What's new, not only the Owner.

---

## 5. Who may do what?

| Action | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| View **Backups** and **Updates** | ✓ | – | – | – |
| Set the passphrase and automatic backups | ✓ | – | – | – |
| Back up, download, delete backups | ✓ | – | – | – |
| Install an update, change the **Release channel** | ✓ | – | – | – |
| Read **What's new** | ✓ | ✓ | ✓ | ✓ |

Resellers do not see these pages.

---

## 6. Frequently asked questions

**I do not see the menu entries Backups and Updates.**
Only the Owner sees them. Ask the Owner of your panel.

**I forgot the passphrase.**
Then the backups made with it cannot be restored. Set a new passphrase, make a
new backup at once and download it.

**Does IPTV OS keep a copy of my backups?**
No. Backups stay on your server and wherever you download them to.

**Can I undo an update?**
There is no button for that. If a new version does not start, the server goes
back to the previous one by itself. For other problems the database copy made
before the update stays on the server (section 2.7).

**Do viewers notice an update?**
The stream agent hands its connections to the new program, so viewers keep
watching, and a source whose provider allows one connection keeps it. Viewers
over HTTPS, movies and catch-up go on from the old program until they end,
for up to an hour; `iptv-agent status` shows it as "Old process" with the
viewers it still serves. They count towards the limits as before and can be
ended in the panel. Changing channels is as fast right after the update as
before it, and recordings go on without a gap.

Some viewers reconnect once, which most players do by themselves:

- over HTTPS, a viewer of a channel with **Direct stream** or a visible
  fingerprint;
- a viewer the old program still serves after an hour, or when the next update
  comes;
- a viewer of a channel with **Minute Delay**, once its delay has passed;
- a player that is paused while the update runs;
- every viewer over HTTPS in the update from a 2.0 version, because the old
  program decides.

An own encoder and a push to another platform connect again within a few
seconds. A source through one of your proxies, and a DASH source, is opened
again. The panel itself is away for a moment while it restarts.
