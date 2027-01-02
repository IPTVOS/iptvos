---
description: "Resellers in IPTV OS: reseller groups and their permissions, a tree of any depth, prices per account, credits, lights and reports, unlimited plans."
---

# Resellers and Credits

**Resellers** sell your lines in their own panel and pay for them with
**credits**. This chapter shows how reseller groups give resellers their
permissions, how you create resellers, set their prices, give them credits,
keep an eye on them and what happens when you disable or delete them, with one
running example: the top-level reseller `muster-media`, its reseller
`kanalwerk` and below that `kanalwerk-ost`.

In the menu you find the accounts under **Customers & sales › Resellers**. The
group has two tabs: **Resellers** and **Reseller Reports**. The groups are under
**Settings › Reseller groups**.

How the panel looks from a reseller's side is explained in the chapter
[The reseller panel](./reseller-panel.md).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Reseller** | An account that sells lines with credits in its own panel. All reseller accounts have the same role; what one may do comes from its group. |
| **Reseller group** | A set of permissions, e.g. **Master Reseller**. Every reseller is in exactly one group. |
| **Permissions** | What an account may do: create sub-resellers, which packages it sells, test lines, own brand, API keys, delete lines (section 2). |
| **Own value** | A permission set on one account instead of its group's value. |
| **Account above** | The reseller an account belongs to. It gets its credits and prices from there. Top-level accounts have none: they deal with you. |
| **Sub-reseller** | Any account below another reseller. |
| **Price** | What a line of a package costs one account, in credits. The account above sets it (section 3, step 3). |
| **Credits** | The currency between you and your resellers. An account pays its price when it creates or extends a line. |
| **Credit history** | Every booking of an account: granted, transferred, spent on lines, refunded. |
| **Unlimited plan** | Instead of credits per line the account pays a fixed plan and creates lines without credits (section 6). |

The short version:

> **The group gives the permissions. The account above sets the prices and
> gives the credits. Everyone sees the whole tree below it, but manages only
> the accounts directly below it.**

```
You (team)
 └─ muster-media      Master Reseller (top level)
     └─ kanalwerk     Reseller
         └─ kanalwerk-ost   Subreseller
             └─ …     any further level
```

The tree has no depth limit. The three groups in the example are the presets
of a new panel; you rename, change and delete them or add your own (section 2).

**Who changes what, who sees what:**

| | Changes | Sees |
|---|---|---|
| **Team** (Owner, admins, staff with the **Resellers** permission) | Every reseller account: group, own values, prices, credits, edit, disable, delete. | Everything. |
| **A reseller** | Only the accounts **directly** below it: their group, own values, prices, credits, edit, disable, delete. | Its whole tree: the accounts at every level below it, their lines, connections, reports and tickets. The permissions and prices of deeper accounts it only reads. |

A reseller never changes itself or the account above it.

---

## 2. Reseller groups

**Settings › Reseller groups** lists the groups: "Every reseller is in one
group; the group gives its permissions. Drag the rows to change the order."

| Column | Content |
|---|---|
| **Name** | The group's name. |
| **Accounts** | How many reseller accounts are in it. |
| **Creates** | The groups its accounts may create sub-resellers in, or **None**. |
| **Packages** | **All packages** or the packages it may sell. |
| **Permissions** | **Brand**, **API**, **Deletes lines** and **2FA required** when on, otherwise **None**. |

**New group** or a click on a row opens the form: **Name** (at most 60
characters) and the permissions. "Every account in the group gets these
permissions, unless the account sets its own. An account never gets more than
the account above it."

| Permission | Effect |
|---|---|
| **Create sub-resellers** | "Opens reseller accounts below its own." |
| **Groups of its sub-resellers** | "The groups it may put a new sub-reseller in." Only with **Create sub-resellers**. |
| **Packages** | "The packages it may sell (lines, extensions, storefront)." **All packages** or a list. |
| **Test lines per day** | "0 = no test lines. Empty: the panel's default (Settings › General)." |
| **Running test lines at most** | "0 = no cap. Empty: the panel's default." |
| **Credits needed for test lines** | "No test line while its balance is below this. Empty or 0: none. Not asked of accounts on an unlimited plan." |
| **Fee for a sub-reseller** | "Credits it pays once for every sub-reseller it creates. Empty or 0: nothing. Nothing is charged when the team creates the account, also while signed in as the reseller." Only with **Create sub-resellers**. |
| **Own brand and DNS** | "Sets its own name, logo and domain; without it the brand of the account above applies." |
| **API keys** | "Uses the API with its own keys (also needs Settings › General › Resellers may use the API)." |
| **Delete lines** | "Deletes its lines (credits back by the refund rule)." |
| **See line passwords** | "Reads the passwords of its lines and the links that contain them. Off: a password is shown once when it is set." |
| **Change line restrictions** | "Sets a line's countries, apps, IP addresses and ISP lock." |
| **Own renewal reminder** | "Writes the text and the address its lines see in the renewal reminder on the screen." Whether and when it is shown is yours (chapter [Lines](./lines.md), section 10). |
| **Require two-factor sign-in** | "Must set up an authenticator app or a passkey at the next sign-in, before anything else. API keys keep working." |

What the newer permissions do in detail:

- **Credits needed for test lines**: below this balance the account creates no
  test line ("Test lines need a balance of at least {n} credits."), in the
  panel and over the API, and its storefront gives no free trials. Nothing is
  charged for it. An account that an unlimited plan covers (its own or the plan
  of an account above it) does not pay per line and is not asked for a balance.
- **Fee for a sub-reseller**: the reseller that creates the account pays it,
  once, booked together with the creation: either the account exists and the
  fee is paid, or neither. The form shows it before ("Creating this account
  costs {n} credits, charged once. Balance afterwards: {after}."). With too
  few credits no account is created. The credit history lists it as
  **Sub-reseller created**. Your team pays nothing, also when one of you
  creates the account while signed in as the reseller (**Sign in as {name}**):
  the form then shows no fee and nothing is booked. An account above that is
  signed in as the reseller acts as the reseller, and the reseller pays. The
  fee does not come back when the account is deleted.
- **See line passwords** off: the **Access** dialog shows **Password hidden**
  with the server and the username only, without the password and without the
  playlist links and the QR code, which contain it. The API gives no password
  either. When the reseller sets a password (new line, **Edit**), it reads it
  once after saving ("Copy the password now. It is not shown again."). The
  portal address of a MAG line carries no password and stays visible.
  **View as customer** still opens the customer area for such a reseller, but
  without the password, the playlist links, the QR code and the button
  **Watch in browser** ("The password and the links that contain it are not
  shown in this view."). An order of a new line shows it the first eight
  characters of its reference, the order number customers quote, in **Orders**
  and in the events its webhooks receive: the whole reference opens the order
  page, which shows the buyer the login.
- **Change line restrictions** off: the reseller cannot change **Restrict
  access** (IP addresses, countries, apps) and the **ISP lock** of a line or
  set them on a new one, nor the server addresses of a restream line. The
  same holds for **Restrict access** in a mass edit and for **Turn into a MAG
  line** when the line has allowed apps, which end with it ("Your account may
  not change a line's restrictions (countries, apps, addresses, ISP lock,
  VPN)."). What is set on a line stays and keeps working.
- **Require two-factor sign-in**: after its next sign-in the account sees only
  **Set up two-factor sign-in** until it has an authenticator app or a passkey;
  the panel refuses everything else. It cannot remove its last second step
  again, neither the authenticator app nor its last passkey ("Set up an
  authenticator app or add another passkey before you remove this one.").
  **Reset 2FA** in the list still works, e.g. after a lost phone: the account
  then sets it up again at its next sign-in. API keys it already has keep
  working; your **Sign in as {name}** is not held up. A billing system's
  **Open in panel** link does not ask for the second step (the API key stands
  for it), but it only opens the panel of an account that has set one up: the
  account signs in once with its user name and password, sets it up, and the
  link works from then on. Until then the link leads to a page that says so.

Below the permissions the form has the **Notice for the group**: "Plain text,
shown to the group's accounts at the top of their panel. Empty: none." With a
text you also set **Show until** ("Empty: until you remove it.") and **Can be
dismissed** ("Each account can hide it for itself. A changed text is shown
again."). Only the accounts of this group read it, not the accounts below
them in other groups.

The presets of a new panel:

| | **Master Reseller** | **Reseller** | **Subreseller** |
|---|---|---|---|
| **Create sub-resellers** | Yes, in **Reseller** | Yes, in **Subreseller** | No |
| **Packages** | All packages | All packages | All packages |
| **Test lines** | Panel default | Panel default | Panel default |
| **Own brand and DNS** | Yes | Yes | No |
| **API keys** | Yes | Yes | No |
| **Delete lines** | Yes | Yes | Yes |
| **See line passwords** | Yes | Yes | Yes |
| **Change line restrictions** | Yes | Yes | Yes |
| **Own renewal reminder** | No | No | No |
| **Require two-factor sign-in** | No | No | No |

The presets ask for no credits before test lines and no fee for a sub-reseller.
Groups you made before these permissions existed behave as before.

**Delete** in a row's **Actions** menu removes a group; groups that could
create accounts in it no longer can. A group that still has accounts cannot be
deleted: "{name} still has {n} account(s). Move them to another group first
(Resellers › the account › Permissions & Prices)."

**What an account ends up with.** For each permission: the account's own value
if it has one, otherwise its group's value, and **never more than the account
above it** has. A package list is cut down to the packages of the account
above, a number to its limit, and a permission the account above does not have
is off. Change a group and every account in it changes at once, except where an
account has its own value.

Three permissions are duties and work the other way round: **Require two-factor
sign-in** applies as soon as the account or any account above it has it, and for
**Credits needed for test lines** and **Fee for a sub-reseller** the highest
value among the account and the accounts above it counts. An account's own
value can ask for more than its group does, whoever sets it. Less than the
group asks is only for your team to set: when a reseller sets a lower value
for one of its sub-resellers, the group's value goes on applying ("Only the
panel's team can set them lower."). A lower value your team has set stays
until your team or the reseller changes that value.

A permission applies from the next click or API request on. When a group loses
one, nothing that exists is changed: lines keep their restrictions and
passwords, sub-resellers stay, API keys go on working within what is left.

---

## 3. The list and the example

### The list

**Customers & sales › Resellers** shows all reseller accounts. At the top you
filter by group (**All** and one tab per group, each with a count), switch
between **List** and **Tree** and search by username, e-mail or company.

The list shows the tree too: every account stands right under the account
above it, indented with a tree line. A new account appears under its parent.
Sorting by a column orders the accounts among their siblings; the tree stays. A
search or a group filter shows each match with the accounts above it (those are
greyed out). The pages hold whole branches: a top-level account is never
separated from the accounts below it (**Rows per page** 25 to 200). Filter,
search, sort and page are in the address, so a link or a reload keeps them.

| Column | Content |
|---|---|
| **Username** | Name, below it company and e-mail. |
| **Group** | The account's reseller group. |
| **Credits** | The current balance. |
| **Lines** | Lines the account owns directly (without those of the accounts below it). |
| **DNS** | Its own DNS, otherwise the one of the account above, otherwise "–". |
| **Status** | **Active**, **Disabled** or **Unverified** (invitation not accepted yet). |
| **2FA** | **On** or **Off**. |
| **Last sign-in** | When the account last signed in, or **Never signed in**. |

The menu at the end of the row (**Actions**):

| Action | Effect |
|---|---|
| **Edit** | Company, DNS, billing model, branding, notes (step 5). |
| **Permissions & Prices** | The account's group, permissions and prices (step 3). |
| **Sign in as {name}** | Opens the reseller panel as the reseller sees it. Only for the Owner and admins, and only for active accounts. |
| **Credits** | Book credits and look at the credit history (section 4). |
| **Send invitation** | Sends a link to set a password again. Only with e-mail sending set up. |
| **Reset 2FA** | Removes 2FA and the account's passkeys, e.g. after a lost phone, and signs it out. |
| **Pause all lines** / **Resume all lines** | See section 7. |
| **Disable account** / **Enable account** | See section 7. |
| **Delete** | See section 7. |

Below the table a link leads to **Reseller groups**.

### Step 1 – Create the top-level reseller

1. **New reseller**.
2. **Account above**: **None (top level)**. "The reseller it belongs to and gets
   its credits from. None: it deals with you directly."
3. **Group**: **Master Reseller**. "The group gives the account its
   permissions. They never go beyond those of the account above."
4. **Username**: `muster-media`. The account signs in with it and can
   change it later under **My Account**.
5. **Access**: choose how the account gets its password:
   - **Send invitation**: the person receives an e-mail with a link (valid
     72 h) and chooses the password. Only works if e-mail sending is set up
     under **Settings › E-mail**.
   - **Set password now**: at least 10 characters. You pass the password on
     yourself.
6. **E-mail**: required. Invitation, password resets and notifications go
   there.
7. **Details** (optional):
   - **Company**: `Muster Media`.
   - **DNS**: the domain the reseller's customers use, e.g.
     `http://tv.example.com`. Empty = the server URL. The playlist links of
     its lines then start with this domain. Only for top-level accounts. The
     reseller points this domain with a CNAME record to the main server (it
     sees the name under **My Account › Your domain**); everything, the streams
     included, then works through it. Resellers never point a domain at a load
     balancer or proxy server. To send one reseller's lines to a load balancer
     under a name of their own, add that name on the server's **Addresses** tab
     with **For** set to **A reseller's lines**.
8. **Notes**: only your team sees them.
9. **Send invitation** or **Create**.

The form has no starting balance. You book credits afterwards (step 4).

### Step 2 – Create an account below it

1. **New reseller**.
2. **Account above**: `muster-media`. The list shows every reseller in tree
   order, with its group.
3. **Group**: the field offers the groups `muster-media` may create
   sub-resellers in, here **Reseller**: "The groups muster-media may create
   sub-resellers in. The group gives the account its permissions, never more
   than those of muster-media." The team can also put it in any other group,
   with **Show every group**.
4. Username `kanalwerk`, access, e-mail and company as above. There is no
   **DNS** field: "Lines use the domain and brand of muster-media until it
   allows an own one."

In practice `muster-media` usually creates `kanalwerk` itself in its reseller
panel (**Sub-Resellers › New sub-reseller**), in one of its sub-reseller groups.
You do not have to do it for it.

### Move an account

**Actions › Move** puts a reseller below another account or at the top level
(**None (top level)**). Only the team can do this. The accounts below it, its
lines and its credits move along, and its group stays.

- The prices set for the account are deleted. It pays the package's credits
  until you or the new account above set new ones.
- Permissions, brand and DNS that come from above change at once, and so does a
  pause of all lines.
- An account with an unlimited plan of its own stays at the top level. End the
  plan first. Below an account with a plan, its lines cost no credits.

### Move several accounts

In the list, tick the accounts and click **Move…** in the bar at the bottom.
Choose the **Account above** (or **None (top level)**). Before anything is
moved, the dialog lists every ticked account with what moves along, e.g.
"Accounts: 3 · Lines: 12 · Credits: 40", and how many special prices are
deleted.
An account that cannot go there is marked with the reason and stays where it
is: **Already there**, **Has an unlimited plan of its own**, **Cannot go under
itself or an account below it**.

**Move ({n})** moves the others in one step: all of them or none. The rules are
those of a single move. Tick an account and an account below it, and both end
up directly under the new account.

### Resellers who register themselves

The sign-in page of the reseller panel says "No account yet? **Register as
reseller**". Whoever registers there becomes a top-level reseller with you,
without credits, in the group of **Settings › General › Group for
self-registered resellers** (default **Master Reseller**). If e-mail sending is
set up, the person first has to confirm the e-mail; until then the account shows
as **Unverified** in the list.

If you do not want this, switch off **Reseller registration** under **Settings ›
General**. It is on at first.

### Step 3 – Permissions & Prices

**Actions › Permissions & Prices** (or **Open** in the **Edit** dialog) opens a
page for the account. Next to its name it shows the group and the account
above it ("below muster-media" or "None (top level)").

**Permissions** card: "The group gives each permission; an own value overrides
it for this account only. An account never gets more than the account above
it."

- **Group**: moves the account to another group. "Another group changes every
  permission the account does not set itself." The account above gets only
  its sub-reseller groups offered; the team gets every group here, also one the
  account above may not create sub-resellers in.
- One row per permission (section 2). Below each it shows **Group: …** (the
  group's value) and **Effective: …** (what the account ends up with). If the
  account above limits it, the badge **Limited by {name}** appears.
- **Group's value** / **Own value**: with **Own value** you set a value for this
  account only, e.g. `kanalwerk` may create no test lines although its group
  may (**Test lines per day** `0`).

**Prices** card: "What a line of each package costs {name}, in credits. Empty:
the package's credits." One row per package the account may sell:

| Column | Content |
|---|---|
| **Package** | Name and duration. |
| **Package credits** | The package's own **Price (credits)**. |
| **{name} pays** | What the account above pays for it (only for accounts with an account above). |
| **Price for {name}** | The price you set. Empty = the package's credits. |

Prices go down the tree: you set them for the top-level accounts,
`muster-media` sets them for `kanalwerk`, `kanalwerk` for `kanalwerk-ost`. The
margin of an account is the difference between what it pays and the price it
sets below. A price below what the account above pays itself is allowed; the row
then says "Below what {name} pays: each line loses {n} credits", and saving
still works.

**Save** stores group, own values and prices together; **Discard** drops the
changes. If you leave the page with unsaved changes, the panel asks first.
The team and the account directly above change this page; accounts
further above only read it ("Only {name} and the team change this account's
permissions and prices; you see them as they are.").

### Step 4 – Give credits

1. In the row of `muster-media`, **Actions › Credits**.
2. **Amount**: `100`. Positive values add credits, negative values remove them.
3. **Note**: e.g. `invoice 2026-104`.
4. **Money received (optional)**: if the reseller paid you in cash or by bank
   transfer, enter the amount of money here. It is kept with the booking.
5. **Book**. The panel says "100 credits booked for muster-media."

`muster-media` now transfers credits to `kanalwerk` itself in the reseller
panel, and can take them back up to `kanalwerk`'s balance. Credits only move
between an account and the accounts directly below it. As the team you cannot
move credits directly between two resellers: you book them off one and onto
the other.

### Step 5 – Edit: company, DNS, branding, notes

**Actions › Edit** opens a dialog. Username, e-mail, password, group and the
account above cannot be changed here.

| Field | Effect |
|---|---|
| **Company** | Display only. |
| **DNS** | Only when the account has the permission **Own brand and DNS**. |
| **Billing model** | Credits per line or an unlimited plan (section 6). |
| **Permissions & Prices** | "Group {group}: its permissions, own values and the credit price of each package." **Open** goes to step 3. |
| **Branding (white label)** | **Brand name**, **Colour**, **Logo** (max. 1 MB) and **Support contact**. Only with **Own brand and DNS**; without it the dialog shows the brand of the account above. |
| **Notes** | Only your team sees them. |
| **Pause all lines** | See section 7. |
| **Disable account** | See section 7. |

Test lines, the API and the own brand are permissions (step 3), not switches in
this dialog.

---

## 4. Credits

### What costs credits

| Action | Credits |
|---|---|
| Reseller creates a line | Its **price** of the package (step 3), charged to the account that creates the line. |
| Reseller extends a line | Its price again. With a bigger package also the difference for the time left ([Lines](./lines.md), section 6). |
| Reseller changes a line's package | A bigger package: the difference for the time left. A smaller one: free, nothing back. |
| Line is deleted shortly afterwards | Back, within the **Credit refund window** (see below). |
| Trial package | Only if its price is more than 0 credits. |
| Team creates or extends | Free. |
| Reseller with an unlimited plan | Free; it pays the plan. |

The account that acts always pays its own price: if `muster-media` creates a
line itself, it pays its price, not the one of `kanalwerk`. A reseller only
creates lines from the packages it may sell.

A balance can **never go below 0**. If it is not enough, the panel says "Not
enough credits." This also applies to your corrections: if you remove more than
the account has, the panel refuses. Team accounts have no credits.

**Refund window:** under **Settings › General › Credit refund window**. A line
deleted within this many minutes after it was created or extended gives its
credits back. Default 30 minutes, 0 = never, at most 1440 (one day). A reseller
deletes lines only with the permission **Delete lines**.

### The credit history

At the bottom of the **Credits** dialog is the **Credit history** with the last
200 bookings. Each row shows amount, reason, note, time, who booked it, and the
balance afterwards ("= …"). The reasons:

| Entry | Meaning |
|---|---|
| **Credits granted** | You booked credits. |
| **Manual correction** | You removed credits. |
| **Received from {name}** / **Given to {name}** | Transfer between an account and the one directly below. |
| **Taken back from {name}** / **Taken back by {name}** | The account above took credits back from the one directly below. |
| **New line {line}** / **Extended line {line}** | Spent on a line. |
| **Package change of line {line}** | The difference for a bigger package. An extension with a bigger package books two rows: the extension and this one. |
| **Refund for line {line}** | Back after a delete within the refund window. The original booking then shows **Refunded**. |
| **Credits bought** / **Bought from {name}** / **Sold to {name}** | Purchase of a credit pack in the shop. |
| **Unlimited plan** | Monthly fee of an unlimited plan. |
| **Account deleted – balance booked out** | Remaining balance on delete (section 7). |
| **Balance carried over** | Starting value from a migration. |

Bookings cannot be changed or deleted. You correct a mistake with a booking in
the other direction. The Owner sees all bookings of all accounts under
**Customers & sales › Orders › Credit ledger**.

---

## 5. Keeping an eye on them

### The tree view with lights

**Tree** shows the whole tree, which you can expand and collapse. Each row
shows:

- a coloured dot (the **light**) and the reasons below it,
- group, status and "{n} below",
- when the account last signed in,
- **Credits** with the estimate "≈ {n} days" for how long the balance lasts,
- lines as **active / lines**,
- **credits / 30 days**: used and passed on in 30 days,
- buttons for credits and edit.

The light compares the balance with the credits used and passed on in the last
30 days, and checks sign-ins and expiring lines. At the top you filter by
colour:

| Light | When |
|---|---|
| **Act now** (red) | Account disabled, the credits run out within 3 days, or the unlimited plan is suspended (lines stopped). |
| **Watch** (yellow) | Credits for less than 14 days, no credits while lines are running, plan not paid, no sign-in for 30 days, or many lines expire this week (at least 3 and at least a quarter of the active ones). |
| **Fine** (green) | None of these. |

The view refreshes every minute.

### Reseller Reports

**Customers & sales › Resellers › Reseller Reports** shows credits and lines per
reseller in a period. Choose **From** and **To** (default: the current month up
to today, the end date counts). Days and months follow the panel's timezone.

- Tiles: **Credits received**, **Credits used**, **Lines created** (with
  "{n} extended") and **Paid (packs)**.
- Chart **Last 12 months**: credits received and used per month.
- Table per account: **Credits received**, **Credits used**, **To
  sub-resellers**, **Lines created**, **Extended**, **Active lines**
  (active / total) and the current balance (**Credits**). It is sorted by
  **Credits used**; a click on a column header sorts differently.
- **CSV** downloads the table. If an account paid in several currencies, it has
  one line per currency; its other figures are in the first of them.

This is how the figures are counted:

| Value | Contains |
|---|---|
| **Credits received** | Booked by you, bought, and transferred from the account above. |
| **Credits used** | Spent on lines and unlimited plans, minus refunds. |
| **Lines created**, **Extended** | What the account itself created and extended (test lines included), also without credits: on an unlimited plan or with a package at 0 credits. Lines without a charge count from version 2.0.7 on. |
| **To sub-resellers** | Transferred or sold to accounts below. |
| **Paid (packs)** | Paid shop orders in the period. Amounts of money you enter by hand when booking do not count here. Different currencies stand side by side; they are not added up. |

> **Note:** Because credits are passed down the tree, the same credit appears
> under **Credits received** at several levels. The total in the tile is
> therefore larger than what you booked yourself.

---

## 6. Credits or unlimited plan

In the **Edit** dialog, **Billing model** shows how an account pays. The default
is "Credits per line (no unlimited plan)."

An **unlimited plan** is a monthly fee in credits instead of credits per line:
the account creates lines of any duration for free, up to the plan's number of
**Active lines**. This number counts for the whole tree, i.e. its own lines and
those of all accounts below. The fee is booked from the account's balance every
month on the day the plan started (on the last day of a shorter month); the
account with the plan pays it, the accounts below pay nothing.

This is how an account gets a plan:

- **Put on plan** in the **Edit** dialog (only for top-level accounts). **Book
  the first month now** charges the first month from the balance right away;
  off = the first month is free.
- Or the top-level reseller picks an enabled plan itself in its panel.

The account cannot switch back to credits itself; only the Owner can, with
**Back to credits**. The lines stay as they are.

If the balance is not enough on the due date, the plan is **Overdue**. After the
grace period (default 3 days) it is **Suspended**: the lines of the account
**and of all accounts below it** stop until it is paid. You create the plans
themselves in the shop under **Unlimited plans** (chapter
[Shop, payments & newsletter](./shop-and-payments.md)).

---

## 7. Disabling and deleting

| | **Disable account** | **Delete** |
|---|---|---|
| Sign-in | Signed out immediately, sign-in blocked until re-enabled. | No longer possible, for good. |
| The account's lines | **Keep running.** | Delete only works once the account has no lines left. |
| Accounts below it | Stay active. | Delete only works once no account is below it any more. |
| Credits | Stay on the account. | The remaining balance is booked out and gone. |
| Branding, DNS, shop | Its own brand and domain no longer apply, its storefront stops selling. | – |
| History | Stays. | Stays in the credit ledger. |

If the account still has lines, the panel says: "This account still owns lines.
Delete or move them first." You move them in **Lines** with the bulk action
**Owner** (see the chapter [Lines](./lines.md)).

> **Tip:** If you only want to stop a reseller, disable it. Its customers keep
> watching, and you can enable it again at any time.

If a reseller's customers should stop watching as well, use **Pause all lines**
in the account's **Actions** menu (or the switch under **Edit**). No line of the
account or of any account below it plays until you choose **Resume all lines**;
players see "This line is paused. Please contact your provider." The lines keep
their own status and their runtime keeps running, so resuming switches on
exactly the lines that were on before. The list shows **Lines paused** next to
the account and **Paused** at its lines. Pausing works independently of
**Disable account**; you can use either or both. A pause the team sets can only
be lifted by the team: the account above cannot resume it (the account shows
"Paused by the panel team").

---

## 8. Frequently asked questions

**I cannot remove credits from a reseller.**
A balance cannot go below 0. Remove at most what the account has.

**A reseller says it paid for credits, but they are not there.**
If it buys through a shop, the credits arrive once the order is paid (see
**Customers & sales › Orders**). For cash or bank transfer you book them yourself with
**Credits**.

**Can I move a reseller to another group?**
Yes: **Permissions & Prices › Group**. The team may choose any group; an
account above only the groups it may create sub-resellers in.

**Can I move a reseller below another account?**
No. The account above is fixed when the account is created. If needed, create a
new account and move the lines there.

**An account below should get its own domain.**
Give it the permission **Own brand and DNS**: as **Own value** on its
**Permissions & Prices** page, or in its group. The account above must have it
too. Then DNS and branding appear.

**A reseller should only sell some packages.**
Set **Packages** in its group, or as **Own value** for this account. Its
storefront then also only sells these packages.

**Why does an account show "Limited by {name}"?**
The account above it has less of this permission. An account never gets more
than the account above it; give the account above more first.

**Does a reseller get credits back when I delete its line?**
Only within the **Credit refund window** after creating or extending (default
30 minutes). The delete dialog shows how many credits go back.

**What does a reseller see of the accounts below it?**
The whole tree: their lines, connections, credits, reports and tickets, and
their permissions and prices, but not those of other branches. It changes only
the accounts directly below it. More in the chapter
[The reseller panel](./reseller-panel.md).

**How do I bring resellers over from XUI?**
The XUI importer takes over the reseller groups, the tree at any depth and the
credits. See the chapter [Moving from XUI.one](./xui-migration.md).
