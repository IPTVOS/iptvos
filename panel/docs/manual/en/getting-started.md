---
description: "Set up your IPTV OS panel, sign in and find your way around the interface, with an overview of which role sees and may do what."
---

# Getting started

This chapter explains how to set up your panel, sign in and find your way
around the interface. It ends with an overview of the roles: who sees and may
do what in the panel.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Admin panel** | The panel for you and your team. This is where you manage channels, lines, packages, servers and settings. |
| **Reseller panel** | A separate panel for your resellers. They sell lines for credits there and only see their own customers. |
| **Access code** | The secret part of the panel address, e.g. `https://panel.example.com/<code>/login`. Each of the two panels has its own. |
| **Owner** | The owner account. It is created during setup and may do everything. |
| **Team** | All accounts that work in the admin panel: Owner, Admin, Staff, Viewer. |

Good to know:

- Team accounts sign in **only on the admin panel**, resellers **only on the
  reseller panel**. Anyone who tries the wrong panel gets the same message as
  for a wrong password.
- Whenever a chapter says **Section › Page**, that is where you find it in the
  menu on the left.

---

## 2. Set up your panel

The very first time you open the panel, it shows the page **Set up your panel**.
There you create the account that manages this panel (the **Owner**). You can
invite more admins later under **Settings › Team**.

> **Setup token:** The installer prints it at the end of the installation,
> once (see [Installation](./installation.md)). While no Owner account exists
> yet, you can show it again on the server with `sudo iptvos setup-token`.

Then go like this:

1. Enter the **Setup token**. The eye icon (**Show**) shows what you typed.
2. **Username**: 3–32 characters; letters, digits, dot, dash and underscore are
   allowed.
3. **E-mail**: you can reset your password through this address later.
4. **Password**: at least 10 characters. The meter below rates it from **Weak**
   to **Strong**. A passphrase of several words works well.
5. Click **Create account and sign in**.

You are signed in straight away and land on the dashboard. From now on the page
**Set up your panel** is gone: opening it again takes you to the sign-in page.

> **Error "The setup token is wrong":** Check the token for typos. After
> 10 failed attempts within 15 minutes you have to wait a moment.

---

## 3. Sign in

The sign-in page is at `/<access code>/login`. Enter
**Username or e-mail** and **Password** and click **Sign in**.

Depending on the settings you also see:

- **"I'm not a robot"**: the ALTCHA spam protection. It runs a short check in
  the browser, without tracking and without a third-party service. You only
  tick the box.
- **Sign in with a passkey**: sign in without a password using a passkey (e.g.
  fingerprint, face recognition or a security key). The button only appears if
  your browser supports passkeys.
- **Forgot password?**: only appears when e-mail sending is set up.

### Two-factor authentication (2FA)

If you have set up 2FA or a passkey (under **My Account**), a second step
follows the password:

1. **Verification code**: enter the 6-digit code from your authenticator app,
   then **Verify**.
2. Or **Use a passkey**.
3. No access to the app? Choose **Use a recovery code** and enter one of your
   recovery codes. Each code works only once.

You have 5 minutes for this step. After that you see "The sign-in step expired"
and sign in again.

### Forgot password

1. On the sign-in page click **Forgot password?**.
2. Enter the e-mail address of your account and click **Send reset link**.
3. Open the link in the e-mail (valid for 30 minutes), enter **New password** and
   **Repeat password**, then **Set password**.

The panel always answers "Check your inbox", even if there is no account for the
address. That way nobody can find out which addresses exist.

### Too many attempts

After more than 10 wrong passwords for one account (or 30 attempts from one IP
address) within 15 minutes, the panel locks for a while:
"Too many attempts. Please wait a few minutes and try again."

### Signed out automatically

Without activity the panel signs you out after a while (default: 20 minutes,
set under **Settings › Security › Protection**, **Sign out panels after inactivity**, chapter
[Security](./security.md)). Shortly before, it asks **Still there?**: **Stay signed in** or **Sign out now**.

---

## 4. The interface

### The menu on the left

The menu is divided into sections. In the admin panel these are:

| Section | What you find there |
|---|---|
| **Monitor** | Dashboard, Servers, Incidents (with the tab Restream suspects), Live Connections, Refusals, Statistics |
| **Customers & sales** | Customers, Lines, Packages, Orders, Shop, Resellers, On-screen messages, Mass Edit |
| **Streams** | Live Streams, Events, Custom Channels, Providers, EPG, Categories, Bouquets, Order |
| **Library** | VOD OS, Movies, Series, Requests, Libraries |
| **Support & Reports** | Tickets, Problem Reports |
| **Settings** | Settings, Team, Maintenance, Audit Log |

You only see the entries your role may open. Some also appear only with the
right plan. Numbers next to an entry (e.g. at **Lines** or **Tickets**) count
live.

On a phone you open the menu with the **Menu** icon at the top left.

### At the foot of the menu

Below the sections you find:

- **What's new** with the installed version beside it (see
  [Backups and Updates](./backups-and-updates.md)). When an update is available,
  the Owner sees "IPTVOS {v} is available" below it.
- **Status page**: opens your panel's status page in a new tab
  (missing when the status page is switched off).
- Your name and role: leads to **My Account**.

**Collapse the menu to icons** turns the menu into a narrow bar of icons; point at
an icon to see its name. **Expand the menu** brings the full menu back.

### Groups with tabs

Some entries combine several pages, e.g. **Shop** (Storefronts, Payments,
Shop statistics, Newsletter), **Resellers** (Resellers, Reseller Reports) and
**Maintenance** (Tools, Backups, Updates, Logs, Support bundle). A click opens the first page. You
reach the others through the tabs at the top of the page.

### BETA and ALPHA

- **Beta**: works, not fully proven yet.
- **Alpha**: early, still changing.

The badges are shown next to the entry in the menu.

### Search

At the top of every page there is **Search…**, or press **Ctrl K** (Mac: **⌘ K**).
With nothing typed it lists what you **Opened last**, the actions and the pages.
The search finds what your account may open:

- **Pages** of the menu,
- **Actions** such as **New line**, **New channel**, **Import M3U**,
  **New ticket** or **Toggle light / dark theme**,
- **Lines** by username,
- **Channels** by name, each also with **Restart: …**. Or type `restart` and the
  name. When somebody is watching, the panel asks first,
- **Movies and series** by title,
- **Accounts** of resellers by name or company,
- **Settings**: a section or a single setting; the page opens at it.

Use ↑ ↓ to choose, ↵ to open and Esc to close.

### Top right

- **Language**: Deutsch, English, Español, Français or Türkçe. The choice also
  applies to the e-mails you get from the panel.
- **Theme**: **Light**, **Dark** or **System** (follows your device).
- **Web player**: opens the web player in a new tab.
- Your name: opens a menu with your account (leads to **My Account**) and
  **Sign out**.

Resellers also see their credit balance there.

---

## 5. Roles: who sees what?

### The team (admin panel)

| Role | What it may do |
|---|---|
| **Owner** | everything, including admin accounts. Only the Owner sees **Maintenance › Backups** and **Maintenance › Updates** and changes the access codes. Other team accounts that open the page's address directly only see a note. |
| **Admin** | everything except the Owner's functions. Creates resellers, but no team accounts. |
| **Staff** | team member with permissions you choose per area (e.g. support: lines and requests only). |
| **Viewer** | read-only access, e.g. for support staff. Sees no passwords and no playlist links. |

For **Staff** you set **None**, **Read** or **Edit** per area:

| Area | Covers |
|---|---|
| **Lines & packages** | Customers, extending, access data |
| **Channels** | Channels, categories, bouquets, providers, EPG |
| **Movies & series** | Libraries, Movies, Series, 24/7 channels |
| **Requests & reports** | Title requests and problem reports of customers |
| **Live connections** | Who watches what; disconnecting viewers |
| **Servers** | Load balancers, system status |
| **Resellers** | Reseller accounts and their credits |
| **Payments** | Orders, credit packs, 11Pay setup; also opens the storefronts |
| **Storefronts** | Shops with their pages and domains |
| **Settings** | Panel settings, notifications, logs |
| **Audit log** | Who changed what |

Every team account sees the dashboard and statistics. Everyone can edit their
own **My Account**. How to create team accounts is explained in the chapter
[Team, My Account and Audit Log](./team-and-account.md).

### The resellers (reseller panel)

All resellers have the same role. What a reseller may do comes from its
**reseller group** (**Settings › Reseller groups**). A new panel has three
groups, which you can change, delete or add to:

| Group | Preset |
|---|---|
| **Master Reseller** | deals with you directly, may create accounts in **Reseller**, own brand and DNS, API keys. |
| **Reseller** | may create accounts in **Subreseller**, own brand and DNS, API keys. |
| **Subreseller** | sells lines under the brand and DNS of the account above it, creates no accounts. |

The tree has any depth. A reseller manages only the accounts directly below
it, sees its whole tree and sets the credit price of each package for the
accounts below it. Resellers always create lines from a
**package** (see the chapter [Packages](./packages.md)).

---

## 6. From an empty panel to the first stream

A new panel shows the card **Set up your panel** on the **Dashboard** to its
Owner and admins. It lists the steps below in this order, opens the right page
for each one (**Open**) and ticks a step off by itself. The card goes once
every step is done, or with its **X** (**Hide the checklist**).

The order matters, because each step uses the one before it:

| # | Step | Where | Why at this point |
|---|---|---|---|
| 1 | **Categories** | **Streams › Categories** | Where a channel appears in the player. Every stream goes into one. |
| 2 | **Bouquets** | **Streams › Bouquets** | What a line may watch. Packages are made of bouquets. |
| 3 | **Provider** | **Streams › Providers** | The source with its connection limit: the panel never opens more streams than the provider allows. |
| 4 | **Streams** | **Streams › Live Streams › Import M3U** | A new channel starts with its first viewer (**On demand**); in the mode **Live** it runs all the time. |
| 5 | **Package** | **Customers & sales › Packages** | What a line gets: bouquets, duration, connections. |
| 6 | **First line** | **Customers & sales › Lines** | A test line is enough to start. |
| 7 | **Test play** | Any player | Open the line and play a channel. The step ticks itself a few minutes after the first play. |
| 8 | **Domain** (owner) | **Settings › Domains** | Customers and resellers sign in at a name instead of an IP address. |
| 9 | **E-mail** (owner) | **Settings › E-mail** | Password resets, invitations and order confirmations need it. |
| 10 | **Your own account** | **My account** | Two-factor authentication or a passkey for the account you are signed in with. |
| 11 | **Backups** (owner) | **Maintenance › Backups** | Automatic backups. They stay on this server, so download one from time to time. |

> **Category or bouquet?** A category orders channels for the viewer: it is the
> folder in the player. A bouquet decides what a line may watch: only you see
> it, in the panel. See [Bouquets & Categories](./bouquets-and-categories).

> **A bouquet you create later:** in **New bouquet**, tick **Add to all
> packages**. Every package then includes it, and the lines on those packages
> get it too. Lines follow their package in general: a bouquet you add to a
> package is given to its lines, one you remove is taken from them. See
> [Packages](./packages).

---

## 7. Frequently asked questions

**I forgot the address of the panel.**
The address contains the access code (`/<code>/login`). Ask the Owner of your
panel. The codes are under **Settings › General** in the **Access codes** card;
only the Owner can change them.

**Signing in says "Invalid username or password", although everything is
correct.**
Check that you are on the right panel: team accounts only on the admin panel,
resellers only on the reseller panel. The message deliberately does not tell
the two apart.

**"Forgot password?" is missing on the sign-in page.**
E-mail sending is not set up. Someone who may edit the settings sets it up under
**Settings › E-mail**. After that the link appears.

**I lost the phone with my authenticator app.**
Sign in with a recovery code or a passkey. If you have neither, the Owner can
choose **Reset 2FA** for your account under **Settings › Team**.

**A menu entry from this manual is missing for me.**
Your role or permissions do not cover it, the area belongs to a paid module
the panel does not run, or (in the reseller panel) your reseller group does not
allow it.
