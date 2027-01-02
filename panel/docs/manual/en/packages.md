---
description: "Packages in IPTV OS: templates for new lines with duration, connections, bouquets and price, for resellers, the shop and trials."
---

# Packages

A **package** is the template new lines are made from: duration, connections,
bouquets and price. Resellers create lines only from packages, and customers buy
packages in the shop. This chapter shows how to create packages and what happens
when you change or delete them, with one running example, "Germany · 1 month".

In the menu you find everything under **Customers & sales › Packages**.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Official package** | A normal line: resellers pay credits, customers can buy it in the shop. |
| **Trial package** | A short test: its lines are marked as trial, it is not sold in the shop. |
| **Credits** | The currency between you and your resellers. A reseller pays a package's credits when it creates or extends a line with it. |
| **Price** | What your own customers pay in the shop and when they renew, in money. |
| **Restream package** | A separate offer for customers who relay channels to their own servers (section 6). |
| **Add-on** | Extra bouquets on top of a line's package, for a price a month (section 7). |

The short version:

> **Resellers pay credits. Customers pay the price in the shop.**

---

## 2. The list

**Customers & sales › Packages** has three tabs: **Line packages**, **Add-ons**
(section 7) and **Restream packages**. The list of line packages shows per package:

| Column | Content |
|---|---|
| **Name** | With the badges **Trial package**, **Disabled** or **Shop** (sold in the shop). |
| **Duration** | In days, for trial packages also in hours. |
| **Connections** | ∞ = unlimited. |
| **Credits** | Price for resellers, **Free** at 0. |
| **Price** | Price in the shop, "–" if not for sale. |
| **Bouquets** | **All channels** or the number of bouquets. |
| **Lines** | How many lines use the package. |

Trial packages are always at the top. A click on a row opens the package,
**New package** creates one.

---

## 3. The example: "Germany · 1 month"

### Step 1 – Basics

1. **New package**.
2. **Enabled**: on. Disabled packages cannot be sold by resellers.
3. **Package type**: **Official package**.
4. **Name**: `Germany · 1 month`. Resellers see the name when they create a line.
5. **Duration**: **1 month** (= 30 days). There are presets from 1 day to
   12 months; 1–3660 days are allowed.
6. **Max connections**: `2`. 0 = unlimited.

### Step 2 – Price for resellers

**Price (credits)**: `1`. A reseller pays this per line, when creating it and on
every extension, unless the account above it set it another price
(**Permissions & Prices**, chapter [Resellers & credits](./resellers-and-credits.md)).
0 = free, no credits are charged.

### Step 3 – Sale to customers (optional)

To sell the package in your own shop:

1. **Offer in the shop and for renewals**: on. New customers can buy it in the
   shop; customers of your own lines can renew with it.
2. **Price (EUR)**: e.g. `9.99`. Without a price the package cannot be offered in
   the shop.
3. Optional:
   - **Minimum price for resellers**: the lowest price a reseller may ask for
     this package in its own storefront.
   - **Other currencies**: a fixed price per currency. Empty = the base price
     converted.
   - **Extra connection** and **Max. extra connections** (0–20): customers can
     add connections in the checkout.

The currency is the one of your payment setup. How to set up the shop is
explained in the chapter [Shop, payments & newsletter](./shop-and-payments.md).

### Step 4 – Presentation in the shop

If the package is in the shop, there is the card **Presentation in the shop**:

| Field | Effect |
|---|---|
| **Shop category** | Where the package appears in the shop. Without a category it is listed under "Plans". |
| **Most popular** | Highlights the package in its category. One per category works best. |
| **Feature points** | One per line, e.g. `2 devices at the same time`. Shown on the plan card. |
| **Badge** | A label on the card, e.g. "Best value". |
| **Compare price** | Shown crossed out next to the price, with the saving. |
| **Tagline** | One line under the name, e.g. "For the whole family". |
| **Translations** | Name, tagline, badge and feature points per extra language. |

Under **Who may buy** you limit when the package is offered (only one of the two
switches can be on):

- **First order only**: a welcome offer. Customers who already paid an order
  cannot pick it, and it is not offered for renewals.
- **Renewals only**: not in the shop for new lines, only when a line is extended.

### Step 5 – Bouquets

Tick the bouquets that lines from this package get, e.g. `Germany`. Without a
bouquet: "No bouquet selected: lines get every channel." More in the chapter
[Bouquets & Categories](./bouquets-and-categories.md).

### Step 6 – Line defaults

The card **Line defaults** holds what a line made with this package starts
with. All of it is optional.

| Field | Effect |
|---|---|
| **Line types** | **All**, **Lines** or **MAG lines**: which kind of line the package is for. With **Lines** no MAG line can be made with it, with **MAG lines** no line with a user name and password. A line of the other kind cannot move to the package either; a line that already has it can always be extended with it. The shop offers such a package without the choice of device. |
| **Allowed countries** | The countries a new line may be used from. Empty = **Any country**. A line's own countries win over the panel's country rule (**Settings › Countries**). |
| **Allowed apps (user agent)** | One per line, part of the user agent. MAG lines take none of them: a box is not an app. |
| **ISP lock** | A line only works from the internet provider it is first used from. |
| **Allow VPN** | Exempt from the VPN / proxy block in the settings. |
| **Preferred stream server** | The stream server the viewers of a line go to when it can serve them; **None: the normal choice** at first. |
| **Output formats** | **MPEG-TS**, **HLS**, **Web player**: what the players of a line may ask for. All ticked at first. |
| **When all connections are in use** | **Refuse the new one** at first; the other rules let another viewer in or keep a line to one home. |

What the fields do on a line: chapter [Lines](./lines.md), section 7.

### Step 7 – Create

At the bottom the panel shows a summary (duration · connections · credits ·
price · bouquets). Click **Create**.

---

## 4. Trial packages

You create a trial package the same way, only with **Package type**
**Trial package**:

- **Duration** in **Hours** (1–720, default 24) or **Days**.
- **Price (credits)** is 0 on new trial packages; you can still charge credits.
- No sale in the shop: the shop cards are not shown.

This is how trial packages are used:

- In the panel through **Customers & sales › Lines › Test line** (see the chapter
  [Lines](./lines.md)).
- In the shop, visitors request a free trial. Which trial packages a storefront
  offers is set in the storefront under **Offer › Free trials**. One trial per
  customer account, and per IP address within the storefront's days (30 unless
  set there).
- Resellers cannot extend a line with a trial package.
- If you extend a test line with a normal package, it becomes a paying line.

How many test lines resellers may create is set under **Settings › General**:
**Test lines per day** (default 5) and **Running at the same time** (default 20).
A reseller group, or a single account on its **Permissions & Prices** page, can
set its own limits (**Test lines per day**, **Running test lines at most**).

---

## 5. How packages work

| Action | What the package decides |
|---|---|
| **New line by a reseller** | The package is required. Duration, connections and bouquets come from the package; the credits are charged. |
| **New line by the team** | The package fills in the form; everything stays editable. Or **Custom (no package)**. No credits are charged. |
| **Purchase in the shop** | The line gets the package's connections (plus bought extra connections) and bouquets. |
| **Extending with the package** | The duration is added; the package's connections and bouquets are applied again (bouquets only if the package has any). A bigger package also costs the difference for the time left. |
| **Changing the package of a line** | Connections and bouquets of the new package, the expiry stays (chapter [Lines](./lines.md), section 6). |

Every new line also starts with the package's **Line defaults**, however it is
made: by the team, by a reseller, in the shop, as a test line, as an activation
code or over the API. Lines brought in by an import keep the values they come
with.

### Changing a package

Changes apply to **future** lines and extensions. Existing lines keep their
connections. The bouquets take effect immediately for all lines of the package:
the package's lines follow. A bouquet you add to the package is given to its
lines, one you remove is taken from them. Bouquets you gave a single line on top
stay; a line without bouquets keeps seeing every channel; a line that would be
left without any takes what the package has. The form says so above the list.

A bouquet for every package at once: **Streams › Bouquets › New bouquet** with
**Add to all packages** (see the chapter
[Bouquets & Categories](./bouquets-and-categories.md), section 4).

### Line defaults and existing lines

The panel remembers for each line which of the four values (**Allowed
countries**, **Allowed apps (user agent)**, **ISP lock**, **Allow VPN**) it still
has from its package and which were set on the line itself. The same goes for
**Preferred stream server**, **Output formats** and **When all connections are
in use**.

- **Extending with the same package** changes none of them.
- **Another package** (by extending or by **Change package…**) gives the line
  the new package's defaults, but only for the values it still had from the old
  package. A value set on the line itself stays.
- **Changing the defaults of a package** leaves the lines it already has as they
  are. To bring them along, click **Apply to its lines…** in the card **Line
  defaults** (save the package first). The window says how many lines change and
  how many keep a value set on the line itself; then **Apply to {n}**.

Lines from before this feature: a value that was set (countries, apps, ISP lock
on, VPN allowed) counts as set on the line itself; an empty or switched-off one
follows the package.

### Deleting a package

The panel asks first and shows how many lines use the package. Those lines keep
their current settings and keep running. Open shop orders for the package can
no longer be fulfilled afterwards, though.

> **Tip:** If you only want to stop selling a package, switch off **Enabled**
> instead of deleting it.

---

## 6. Restream packages

In the **Restream packages** tab you create offers for customers who relay
channels to their own servers. They buy a line with a fixed number of
connections (one per relayed channel) for a price per month, for the periods
each storefront sells (**Storefronts › Offer**). Restream packages never appear where line packages are chosen.

**New restream package** opens a dialog:

| Field | Effect |
|---|---|
| **Name** | e.g. `Restream 50`. |
| **Type** | **Live** (live channels) or **VOD** (movies and series). |
| **Connections** | One per relayed channel, default 50. |
| **Price per month** | Longer periods get the **Discount per period** below. |
| **Trial (days)** | 0 = sold per month. Otherwise a paid trial, once per customer, with a one-off price. |
| **VOD add-on discount (%)** | Live only: discount on a VOD package bought together with this live package. |
| **Discount per period (%)** | Off the monthly price when a customer pays 2–12 months or 2 years ahead (0–90 %). A period without its own value gets the one below it, e.g. 4 months = the 3-month discount. It sets a period's automatic price; a storefront can set its own. |
| **Enabled** | Off: not sold any more; existing restream lines keep running. |

Plus shop category, **Most popular**, feature points, translations and bouquets
as for line packages. Restream packages have no credits: restream lines are only
created through the shop or by the team. A customer who renews with a bigger
restream package also pays the difference for the time left.

If restream sales are off, the page tells you. You switch them on under
**Shop › Storefronts**, tab **Payments**, card **Restream packages**
(**Sell restream packages**).

---

## 7. Add-ons

An **add-on** is a small package on top of a package: extra bouquets such as
"Sports" or "Kids" for a price a month. A line gets it in addition to the package
it already has. An add-on is never sold alone, and it never appears where a
package for a line is chosen.

### Creating an add-on

**Customers & sales › Packages**, tab **Add-ons**, **New add-on**:

| Field | Effect |
|---|---|
| **Name** | e.g. `Sports`. Resellers see it when they add it to a line. |
| **Price a month (credits)** | What a reseller pays for 30 days. 0 = free. You can set another price per reseller account (**Permissions & Prices**, as for packages). |
| **Price a month in the shop (EUR)** | What a customer pays for 30 days in the customer area (the label names your main currency). Empty: customers cannot buy or renew it themselves. **Minimum price for resellers** and **Other currencies** work as for a package. |
| **For which packages** | **All packages**, or only the packages you pick. A line with another package cannot get the add-on. Trial packages are not in the list: test lines take no add-on. |
| **Enabled** | Off: resellers can no longer add or renew it. Lines that have it keep it until it ends. |
| **Bouquets** | What the add-on adds. At least one. |

The list shows **Name**, **Credits a month**, **Shop, a month**, **Bouquets**, **For packages** and
**Lines** (how many lines have it). An add-on that lines have cannot be deleted:
switch off **Enabled** instead.

Resellers may use an add-on if their permission **Packages** allows it. With
**All packages** that is every add-on; otherwise tick the add-ons in the same
list as the packages (they are marked "Add-on").

### What an add-on costs

The rule is the same everywhere, in the panel and over the API:

> **price a month × days ÷ 30, rounded up to 0.1 credit**

- **Days** are the days the line still runs. Every day that has begun counts,
  in spans of 24 hours from now: 14 days and 1 hour left are 15 days, one hour
  left is 1 day.
- A month is always 30 days, whatever the calendar says.
- The credits are taken at once, and the add-on **ends on the same day as the
  line**.

Example: "Sports" costs 6 credits a month, the line runs for another 15 days:
6 × 15 ÷ 30 = 3 credits. With 10 days left: 6 × 10 ÷ 30 = 2 credits.

The team pays no credits, and neither does a reseller with an Unlimited plan.

### Add-ons in the shop

An add-on with a **Price a month in the shop** is sold to customers in the
customer area, where the line is renewed. It is not on the shop's pages and
cannot be ordered together with a new line: the customer buys the line first.

- **Buying.** At the line, the card **Add-ons** lists what the line has
  ("Included until <date>") and, under **Add to this line**, the add-ons that
  fit its package. The price is the same rule in money: price a month × days
  until the line's end ÷ 30, rounded up to the cent. It is paid like a renewal
  and put on the line when the payment is there.
- **Renewing.** The card **Renew** lists **Add-ons of this line**, ticked, each
  with its price for the period (a month × the months of the period). An add-on
  the customer unticks is not renewed and the row says on which day it ends. An
  add-on without a shop price cannot be renewed by the customer; the card says
  so and names the day it ends. You or the reseller can renew it in the panel.
  If the customer renews with another package that an add-on is not for, the
  card says that the add-on ends as soon as the renewal is paid. In a reseller's
  storefront an add-on the reseller's credits no longer cover is not offered for
  renewal; the line itself is.
- **The order keeps what was agreed.** A price you change later, or an add-on
  you switch off, does not change an order that is already open.
- **In storefronts.** **Shop › (storefront) › Offer**, card **Add-ons**: the
  **Panel price** and an **Own price a month** for that storefront. In a
  reseller's storefront the price never goes under your **Minimum price**; each
  sale costs the reseller the add-on's credits for the time sold, and a
  reseller sells only the add-ons its permission **Packages** allows and that
  cost credits. Coupons are for packages and do not lower an add-on bought
  alone.

A payment can arrive when the add-on can no longer be delivered as it was
bought. Then the order is marked paid, nothing is added for that amount, and
**Orders** shows the reason with the amount so that you can settle it with the
customer. What happens in each case:

| Case | What happens |
|---|---|
| Paid after the line's term had ended | Nothing is put on the line. |
| Paid twice (the line already has the add-on to that day) | It is not added again. |
| Paid twice for some of the days (two orders for the same add-on, with a renewal in between) | It is added to the later day. **Orders** shows the amount paid for the days the line already had, and a reseller pays credits only for the new days. |
| The line no longer has the add-on to renew, it no longer fits the package, or the line takes none | Nothing is added for it; the line itself is renewed. |
| The line was renewed before the add-on was paid | The add-on runs to the day it was paid to, not to the new end. |
| Paid some days after the order | The add-on starts when the payment is there and ends on the day that was ordered. |
| A renewal is paid after the line expired | As for the line: the new period starts on the day of payment, and the add-ons run with it. |

### Which lines take an add-on

An add-on needs days to be paid for and bouquets to add to. These lines take
none, and the window says why:

| Line | Why not |
|---|---|
| Without a package | An add-on comes on top of a package. |
| Test line | Renew it with a paid package first. |
| Switched off or banned | Its days would be paid for and not used. |
| Expired | Renew it first. |
| Never expires | There are no days to charge for. Give the line the bouquets themselves. |
| Activation code nobody has played yet | Its last day is not known yet. |
| Without bouquets of its own (**All channels**) | It watches every channel already. |
| Restream line | Restream lines have restream packages. |

How to add, renew and remove an add-on on a line: chapter
[Lines](./lines.md), section 6.

### What the line watches

The line's own bouquets stay as they are; the add-on's bouquets are kept apart
and come on top. So nothing that sets a line's bouquets (editing the line, mass
edit, a package change, an import, turning it into a MAG line) loses an add-on.
When you change the bouquets of an add-on, all lines that have it follow at
once.

An add-on ends with its line. When you set a line's **Expiry date** by hand (in
the line's form or with a mass edit), its add-ons get the same end and nobody
is charged, exactly as for the package. A line you set to never expire keeps
them. An end that comes with an import does not move them: they end on the day
they were paid to.

---

## 8. Frequently asked questions

**A reseller does not see my new package.**
Check that it is **Enabled**. Resellers only see enabled packages, and only
those their permission **Packages** allows (their group or **Permissions &
Prices**).

**I raised the connections in the package, but the customers still have the old
number.**
Of a package's changes only its bouquets reach the existing lines by
themselves; connections apply to new lines and extensions.
Change existing lines with a bulk edit (**Connections**).

**The package does not appear in the shop.**
It needs **Offer in the shop and for renewals**, a price above 0 and **Enabled**.
Trial packages are never sold. With **Renewals only** on, it only appears when
extending.

**What does a package with 0 credits cost?**
Nothing, unless the account above a reseller set it a price. Otherwise
resellers create and extend lines with it for free.

**Can I change the order of the packages?**
No. Trial packages are at the top, then the packages in the order you created
them.
