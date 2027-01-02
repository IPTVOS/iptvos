---
description: "Connect WHMCS to your IPTV OS panel with the IPTV OS module 1.0: install it, run the setup wizard, keep WHMCS and the panel in step with IPTV OS Manager, import existing lines, update by one click and roll back, the client area, who takes the money, the Reseller API v1."
---

# API & WHMCS

If you bill your customers in WHMCS, the **IPTV OS module for WHMCS** lets
WHMCS do the work in the panel: when a customer orders, WHMCS creates the
line; when an invoice stays unpaid, it suspends the line; when an invoice is
paid, it renews the line; when a service is cancelled, it deletes the line.
Your customers find their login, playlist links and a QR code in the WHMCS
client area.

The module comes in one zip with two parts:

- **IPTV OS**, the provisioning module. It turns WHMCS actions into calls to
  the panel and shows the client area.
- **IPTV OS Manager**, the addon. It brings the **setup wizard**, a dashboard
  of your panels, the reconciliation of WHMCS against the panels, the import
  of existing lines, the activity record and the update notices. The
  provisioning module also works without it, but the wizard needs it.

The module shows its texts in your WHMCS language: English, German, Turkish,
French or Spanish. This page quotes the English ones.

Behind this is the **Reseller API v1**, a fixed interface of the panel under
`/api/v1`. The module uses it, and your own programs can use it too.

The running example: you are the reseller `kanalwerk-ost` and bill your
customers in WHMCS at `billing.example.com`. Your WHMCS server calls out from
the address `203.0.113.10`. You want to sell your panel packages in WHMCS,
and your storefront should send buyers to the WHMCS cart instead of the
panel's checkout.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Reseller API v1** | The fixed interface for billing systems under `/api/v1`. It does not change; anything incompatible comes as a new version. |
| **API key** | The key WHMCS signs in with (`ipk_…`). It acts as your account, with your lines and your credits. |
| **Scope** | What a key may do, e.g. `lines:write` = create, change, renew and delete lines. |
| **WHMCS / provisioning** | The key preset for a billing system: lines, packages and credit balance, nothing else. |
| **Allowed IP addresses** | The addresses a key may be used from. Calls from anywhere else are refused. |
| **IPTV OS** (module) | The provisioning module for WHMCS 9. It turns WHMCS actions into API calls. |
| **IPTV OS Manager** (addon) | The addon in **Addons › IPTV OS Manager**: setup wizard, dashboard, reconciliation, import, activity, settings and updates. |
| **Reconciliation** | IPTV OS Manager compares WHMCS' services with the panel's lines and lists every mismatch with a fix. |
| **Idempotency-Key** | A name for each write call. If WHMCS repeats a call, the panel answers the first result again and charges nothing a second time. |
| **external_ref** | The WHMCS service id, stored on the line. It lets WHMCS find its line again, and the panel never charges such a line itself. |

The short version:

> **Create a key with the preset WHMCS / provisioning and limit it to your
> WHMCS server's IP. Unpack the module into WHMCS, activate IPTV OS Manager
> and let the wizard set up the server, the products, the welcome e-mail and
> the billing. Keep enough credits; WHMCS orders fail when they run out.**

---

## 2. Before you start

- **WHMCS 9.0 or 9.1** on **PHP 8.2, 8.3 or 8.4** with cURL. Older versions
  are not supported: below WHMCS 9.0 or PHP 8.2, IPTV OS Manager does not
  activate and **Test Connection** fails, each with the reason (section 16).
- **The module zip**, `iptvos-whmcs-<version>.zip`. Your panel offers the
  matching version on **My Account › API keys** under **WHMCS module**
  (section 3).
- **The API must be allowed for your account.** For the team it always is. For
  resellers, two things decide (section 13): the operator's setting
  "Resellers may use the API" and the permission **API keys** of the account and
  of every account above it. If one is off, **API keys** shows: "The API is
  switched off for your account, so your keys do not work. Ask the account
  above you or the panel team."
- **Packages** you may sell. A reseller sees the enabled ones only.
- **Credits** for a reseller account without an unlimited plan: every line
  WHMCS creates or renews costs the package's credits, as in the panel
  (section 7).
- **A Full Administrator in WHMCS.** Only a Full Administrator can run the
  wizard and update the module.

---

## 3. Install the module

### Create the API key

1. In the panel, open **My Account** and go to the card **API keys**. "For
   your shop, billing system (e.g. WHMCS) or scripts. A key never has more
   permissions than your account."
2. Click **New API key**.
3. **Name**: `WHMCS`. "Where the key is used, so you can recognise it later."
4. Under **What the key may do** choose **WHMCS / provisioning**: "For a
   billing system: create, change, renew and delete lines, read packages and
   the credit balance. No sub-accounts, credit transfers or webhooks."
5. Tick two more scopes if you want what they bring. **WHMCS /
   provisioning** has neither (`storefront:write` is only in **Full**,
   `panel:login` in no preset), so the key then shows **Custom** instead of
   **WHMCS / provisioning**:
   - `storefront:write`: "Read and set your storefronts' external-shop
     addresses (a billing system's setup wizard fills in its order links)".
     The wizard needs it to switch your storefront to WHMCS (step 5).
   - `panel:login`: "Open the panel signed in as your account with one-time
     links ("Open in panel" in WHMCS); never part of a preset".
6. Under **Allowed IP addresses** enter your WHMCS server: `203.0.113.10`.
   "One IP or CIDR range per line, e.g. your WHMCS server. Empty = any
   address. Calls from other addresses are refused and logged in the audit
   log." If you do not know the address, leave the list empty for now: the
   wizard shows it (step 1).
7. **Create** and copy the key: "Copy the key now – it is shown only once.
   Treat it like a password."

You can change the scopes and the addresses later with the pencil (**Edit
key**). The key itself stays the same. More about the presets in
[Team & account](./team-and-account.md#_6-6-api-keys).

> **Tip:** The IP allow-list is the cheapest protection there is. If the key
> ever leaks, it is useless from any other address. If your WHMCS server gets
> a new address, change the list first, otherwise every order fails with "This
> API key may not be used from {ip}."

### Download and unpack

On the **API keys** card, the section **WHMCS module** says: "Already bill in
WHMCS? Unpack this zip into the WHMCS folder and add the panel as a server, with
a key of the “WHMCS / provisioning” preset. WHMCS then creates, suspends, renews
and deletes your lines by itself. This version is made for this panel." Click
**Download**. Next to the button are the file name, the version, the size and
the SHA-256 checksum (click it to copy). Without a module the section says:
"This panel build has no WHMCS module. It comes with every release."

Unpack `iptvos-whmcs-<version>.zip` into your WHMCS folder. It holds two
folders, `modules/servers/iptvos/` and `modules/addons/iptvos/`; nothing else
in WHMCS is touched.

### Activate IPTV OS Manager

1. In WHMCS: **System Settings › Addon Modules**, at **IPTV OS Manager**
   click **Activate**. The addon first checks the WHMCS and PHP versions,
   then makes its tables: "IPTV OS Manager is active: its activity table is
   ready."
2. Click **Configure**. Under **Access Control**, tick the admin roles that
   may open IPTV OS Manager. The same page has three settings:

| Setting | What it does |
|---|---|
| **Client area accent colour** | "Optional, e.g. #0f766e: the colour of the client area's buttons and tabs. Only needed for Bootstrap 3 themes such as Six; Twenty-One uses the theme's own colour." |
| **Powered by IPTV OS** | "Show "Powered by IPTV OS" under the client area." Off by default. |
| **E-mail about new versions** | "One e-mail to the admins (WHMCS' system e-mails) for each new version of the IPTV OS module." |

Then open **Addons › IPTV OS Manager**. As long as WHMCS has no IPTV OS
server, the setup wizard opens by itself.

---

## 4. The setup wizard

The wizard (**IPTV OS Manager › Setup**) does the setup in six steps:
**Connect**, **Server**, **Products**, **E-mails**, **Billing** and
**Checklist**. "Every step shows what it will create before it does it. You
can run the wizard again at any time; what exists already is updated, not
duplicated." Each step lists its plan with the marks **Create**, **Update**
and **Keep** under "The wizard will make these changes in WHMCS:". Step 4
has **Skip this step**.

Later you start it again with **Run the setup** on IPTV OS Manager's page.
Only a Full Administrator can run it: "Only a Full Administrator can run the
setup." What the wizard changed is in WHMCS' admin activity log, as "IPTV OS
Manager setup: …".

### Step 1 – Connect

![Wizard step 1: connected, with What the panel says and the allow-list check](/whmcs/wizard-step1-connect.png)

**Connect your panel**: enter the **Panel address** ("The address you sign in
to your panel with.") and the **API key** from section 3, then click
**Connect**. The wizard asks the panel and shows **What the panel says**:

- **Account** with its role, and **Credits** ("credits left", or "not billed
  in credits (the panel's team)"),
- **API version** and **Panel version**,
- **Key may**: the key's scopes by their names, e.g. `lines:write`. A scope
  WHMCS does not need is marked "Not needed by WHMCS"; a missing one shows
  "– missing".

If the key lacks a scope WHMCS needs, the wizard stops: "The key lacks
{scopes}. Create a key with the "WHMCS" preset and connect again." If the key
may do more than WHMCS needs (`account:read`, `account:admin`), it warns:
"This key may do more than WHMCS needs." Without `storefront:write` it notes
that step 5 cannot switch your storefront; without `panel:login`, that **Open
in panel** stays a plain link. If the panel's API is too old, it says
"Update your panel first".

Below is the **IP allow-list** box: "This WHMCS server calls the panel from
this address. Add it to the key's allow-list in the panel, then check it
here." It shows the **Outgoing IP of this WHMCS server**. Add it to the key's
**Allowed IP addresses** in the panel and click **Check allow-list**:

| Answer | Meaning |
|---|---|
| "Works: the panel saw {ip}, and the key only allows its {n} listed address(es)" | All set. |
| "The key works from any address. Add {ip} to its allow-list." | The list is empty. It works, but limit it. |
| "The panel saw {ip}, which is not on the key's list; check your proxy or NAT." | The address on the list is not the one WHMCS calls from. |

"Nothing is saved in WHMCS until the next step. The key is stored encrypted
in the WHMCS server record." Continue with **Next: Server**.

If WHMCS already has IPTV OS servers, the step lists them under **Panels
already set up**; **Continue with this panel** runs the wizard for one of
them.

### Step 2 – Server

The plan shows the server "IPTV OS – panel.example.com" with the module
IPTV OS, the address and the API key from step 1, encrypted, and the server
group "IPTV OS" (fill type: the least full server first). Click **Create
server and continue**. A server that is already there gets the key and the
address again (**Update server and continue**).

"More than one panel? Finish this one, then run the wizard again with the
other panel's address and key. Each panel gets its own server in the same
group."

### Step 3 – Products

![Wizard step 3: choose the packages to sell](/whmcs/wizard-step3-products.png)

**Choose what to sell**: the wizard loads the panel's packages with their
**Duration**, **Connections** and **Suggested price**. Tick the packages you
want to sell and choose how:

| Choice | What you get |
|---|---|
| **One product per package** | "e.g. "Family · 12 months", billed once per term". A package of a month, a quarter, half a year or a year (e.g. 30, 90, 180 or 365 days) is billed in that cycle; any other duration as **one-time**; a trial package is a **free trial**. |
| **One product, a package per billing cycle** | "monthly, quarterly, semi-annually, annually": one product, and for each cycle the package it sells. A cycle can only have one package; trial packages cannot be chosen here. |

**Suggested price** is credits × your factor, in WHMCS' default currency:
"Only a suggestion for new products. WHMCS keeps the price you set." In the
example you set the factor to `0.45`: a package of 10 credits is suggested at
4.50.

For each package you can change the **Product name** and the **Type** (**Line**
or **MAG box**). Then click **Create and update the products**. What happens:

- New products go into the product group "IPTV", **hidden**: "Nothing is on
  sale until you press Publish in step 6."
- A product from an earlier run "Gets the package, type and server group; its
  name, price and visibility stay".
- Each product gets the admin-only custom field **Line ID**, which links the
  service to its panel line. MAG products also get **MAC address**, which the
  client fills in at the order.

### Step 4 – E-mails

**Welcome e-mail**: the wizard installs the product e-mail template **IPTV
access details** in English, German, Turkish, French and Spanish. A language
you already edited in WHMCS stays as it is. The template becomes the welcome
e-mail of the wizard's products that have none yet; a product's own choice
stays. The step shows a **Preview** with sample data.

The module fills in these merge fields: `{$iptv_server}`, `{$iptv_line_type}`,
`{$iptv_m3u}` and `{$iptv_portal}`. The login comes from WHMCS:
`{$service_username}` and `{$service_password}`. "The e-mail never contains
the password: your customers find it in the client area." The same goes for
the playlist and the portal address. You edit the template later under
**System Settings › Email Templates**.

Click **Install e-mail and continue**, or **Skip this step**.

### Step 5 – Billing

"Who bills your customers? Only one place takes the money."

| Choice | What it does |
|---|---|
| **My panel** | "The panel's storefront stays as it is. WHMCS only bills the services you sell in WHMCS." |
| **WHMCS** | "The panel storefront sends buyers to WHMCS and takes no payments: every order and renewal goes through WHMCS." |

With **WHMCS**, choose the **Storefront**. The wizard shows each package's
**Order link in the storefront** (the WHMCS cart of its product; a package you
do not sell in WHMCS shows "not sold in WHMCS · stays as it is") and the address for **Renewals and the
client area**, your WHMCS client area. Under **Customer sign-in on the
panel** choose:

- **Read-only**: "Customers still see their lines, access data and devices on
  the panel and open tickets, but pay nothing there."
- **Off**: "The panel refuses the sign-in and links to your WHMCS client area.
  Free trials on the panel stop."

If the storefront has unpaid checkout orders, the wizard says so: "{n} unpaid
order(s) of the panel's checkout stay open, but customers are no longer shown
how to pay them." Click **Save and continue**.

**WHMCS** needs two things: the key scope `storefront:write` ("The key lacks
the scope storefront:write. Add it to the key in the panel (Account › API
keys), or choose "My panel".") and an https address for WHMCS: "Set WHMCS'
System URL to its https:// address first (System Settings › General
Settings)." What the switch means for your customers is in section 12.

### Step 6 – Checklist

![Wizard step 6: the checklist after Publish](/whmcs/wizard-step6-checklist.png)

The **Checklist** shows each step's state ("{n} of {m} done"); a step not done
yet shows **Not done yet** and links back to it.

**Test order**: **Run test order** "Creates a line on "{package}" and deletes
it again at once." It needs a free trial package in the panel; without one the
button is off: "The test order needs a free trial package in the panel." When
it passes: "Created line {line} on "{package}" and deleted it again in {seconds}
s. No credits used."

**Publish {n} product(s)** makes the hidden products visible in your WHMCS
order form. Only now is anything on sale. **Open IPTV OS Manager** takes you
to the dashboard (section 9).

---

## 5. Setting up by hand

Without the addon, or for a product the wizard did not make, you set up
server and product in WHMCS yourself.

**Server**: **System Settings › Servers › Add New Server**.

| Field in WHMCS | What you enter |
|---|---|
| **Module** | **IPTV OS** |
| **Hostname** | The panel's address, e.g. `panel.example.com`. With a scheme, port or path, such as `https://panel.example.com:8443`, it works too. |
| **Password** | The API key. Alternatively in **Access Hash**. |
| **Username** | Optional: the panel's access code, the part after the domain in the panel's address (`https://panel.example.com/x7k2/` → `x7k2`). Only used for the **Open in panel** link without `panel:login`. |
| **Secure** | On (https). |

**Test Connection** asks the panel who the key is and checks that it may read
and write lines and read packages, and that the panel's API is not too old
(section 16). Put the server into a server group, as usual in WHMCS.

**Product**: create a product of type *Other*, then on **Module Settings**
choose **IPTV OS** and the server group. WHMCS loads the panel's packages and
shows each one as e.g. "Premium – 30 days, 2 connections, 10 credits".

| Setting | What it does |
|---|---|
| **Package** | "The panel package of a new line and of every renewal." Required. |
| **Package (monthly)**, **(quarterly)**, **(semi-annually)**, **(annually)** | "Optional: when the service is billed this way." One product then sells every duration. Empty ("— as "Package" —") = **Package**. |
| **Line type** | **Line (M3U / Xtream)** or **MAG box**. |
| **Username** | **The service's WHMCS username**, **Random** or **The client's e-mail prefix**. If that prefix is taken, the line gets `prefix.<service id>`. |
| **Trial product** | "A trial package: the line is not renewed." |

For a **MAG box**, add a configurable option or a custom field named exactly
**MAC address**. Without a MAC, creating fails: "A MAG line needs the box's MAC
address (configurable option or custom field "MAC address")."

The panel accepts usernames of letters, digits and `_ . @ -` (up to 64
characters), and passwords of 4 to 72 characters without `/ ? # &` or spaces.
If the password WHMCS generated contains one of those, the module makes a new
one and saves it in WHMCS before it calls the panel.

---

## 6. What WHMCS does in the panel

| In WHMCS | In the panel | Good to know |
|---|---|---|
| **Create** | Creates the line with the product's package. | The WHMCS service id is stored on the line as `external_ref`, the line id in the service's **Line ID**. |
| **Suspend** | Suspends the line (it stops playing). | Free; the expiry stays. |
| **Unsuspend** | Switches the line back on. | Free; the expiry stays. A banned line stays banned (`line_banned`). |
| **Terminate** | Deletes the line. | Credits come back only inside the refund window (section 7). A line already deleted in the panel counts as done. |
| **Renew** | Adds the package's days to the expiry. | The package of the service's billing cycle. One renewal per paid invoice (section 8). Refused for a trial product. |
| **Change Package** (upgrade/downgrade) | Moves the line to the new product's package. | The expiry stays; an upgrade costs the pro-rated difference (section 7). |
| **Change Password** | Sets the new password in the panel. | |
| **Sync from panel** (admin button) | Reads the line and takes its username into WHMCS. | Also finds a line whose id was lost. |
| **Reset password** (client button) | A new password in the panel and in WHMCS. | |

If the saved line id is missing, the module first looks the line up by its
`external_ref`. If the panel does not know the line either, **Suspend**,
**Unsuspend**, **Renew**, **Change Package**, **Change Password** and **Reset
password** fail with "The panel has no line for this service (create it first,
or "Sync from panel")." **Terminate** counts it as done.

When the panel refuses something, WHMCS shows the panel's message and its
fixed code, e.g. `Not enough credits. [insufficient_credits]`. The codes are
listed in section 14.

> **Note:** A line the panel's team has **banned** cannot be switched back on
> through the API, not even with an operator key. Unsuspend answers
> `line_banned`; the ban is lifted in the panel only.

---

## 7. What costs credits

WHMCS uses your credits just as you do in the panel. The team (operator keys)
and resellers on an unlimited plan pay no credits.

| Action | Credits |
|---|---|
| **Create** | The package's credits. Too few: nothing is created, WHMCS marks the action as failed with `insufficient_credits`. |
| **Renew** | The package's credits again. If the renewal also moves the line to a bigger package, the difference for the time left is added, as with an upgrade. Too few: nothing is extended. |
| **Suspend** / **Unsuspend** | Free. The expiry is not touched; WHMCS decides when to renew. |
| **Terminate** | Free. Credits come back only if the line is deleted within the **Credit refund window** after it was created, renewed or moved to another package (default 30 minutes, see [Resellers & credits](./resellers-and-credits.md#_4-credits)). |
| **Change Package** – upgrade | The difference, pro-rated by the time the line has left, rounded up to the next 0.1 credit. The expiry stays. |
| **Change Package** – downgrade | Free, and nothing is refunded. |
| **Import** (section 9) and **Re-link** | Free. |

**The upgrade in numbers.** For two packages of the same length:
`(new credits − old credits) × remaining days / package days`.

Example: a line on "Basic" (30 days, 10 credits) has 15 days left. The customer
moves to "Premium" (30 days, 16 credits). Cost: (16 − 10) × 15 / 30 = 3 credits.
The line keeps its expiry date.

If the packages have different lengths, the panel compares the credits per
day: (new credits / new days − old credits / old days) × remaining days,
rounded up to the next 0.1 credit. If the new package costs less per day, it counts as a downgrade and
is free. An expired line also pays nothing for a change. In the credit history
the booking appears as **Package change of line {line}**.

In the panel you change the package with **Change package…** ([Lines](./lines.md),
section 6), at the same price. Trial lines and trial
packages cannot change package; a trial line becomes a paid one when it is
renewed with a paid package.

### Low credit alert

So that WHMCS orders do not suddenly fail, set an alert. Resellers find it on
**My Account › API keys** under **Low credit alert**: "When a line you create,
renew or move to another package – in the panel or through the API – takes
your balance below this number, you get an e-mail and the credits.low webhook,
so orders of your billing system do not suddenly fail. 0 = off."

In the example you set **Alert below** to `50` credits and **Save**. Shop
orders of your storefronts do not trigger the alert.

IPTV OS Manager can warn in WHMCS too: **Settings › Low-credit alert below**
("Credits; 0 = the threshold set in the panel (Account › API keys).") and
**Alerts go to**. The daily cron then e-mails "IPTV OS: low credits on
{panel}", and the dashboard shows the credits against the threshold.

---

## 8. No double charges

Networks fail: WHMCS sends a renewal, the answer gets lost, WHMCS tries again.
So that this does not cost you twice, the module sends a name with every write
call, the **Idempotency-Key** (`whmcs:<service id>:<action>:<invoice or time>`).
The panel remembers it for 48 hours. A second call with the same name gets the
first successful answer again and is neither run nor charged a second time. A
call that failed is not remembered: nothing changed, so the same call runs
again, for example after you topped up your credits. If the panel booked the
call and only its answer was lost, the call counts as done.

- **Renew** is tied to the service's newest paid invoice. A second renewal of
  the same invoice, whether a retry or a second click, neither charges nor
  extends. It still counts as a success, so a Renew that WHMCS queued after a
  lost answer can be completed. The activity log notes "Already renewed for
  invoice #N". The same holds for **Renew in panel** in the reconciliation.
- Within one call, the module repeats timeouts and temporary errors (502–504)
  with the same name. A 429 is only repeated when the panel asks to wait at
  most 5 seconds. When the key's minute is used up (the panel says 60
  seconds), the call fails with `rate_limited`; run it again after that
  minute.
- If WHMCS runs a **Create** again whose answer was lost, the panel answers
  `external_ref_taken`. The module then takes over the line it made the first
  time instead of creating a second one.

---

## 9. IPTV OS Manager

**Addons › IPTV OS Manager** has the tabs **Dashboard**, **Reconciliation**,
**Import**, **Activity** and **Settings**. Who may open it is set in WHMCS
(**System Settings › Addon Modules › IPTV OS Manager › Access Control**).

### Dashboard

![IPTV OS Manager: Dashboard with panels, reconciliation and recent activity](/whmcs/manager-dashboard.png)

At the top: **Panels reachable** (with the slowest answer), **Lowest credit
balance** (with the alert threshold), **Open mismatches** (with the last check)
and **Active services** (with how many are suspended).

The table **Panels** lists each IPTV OS server of WHMCS:

| Column | What it shows |
|---|---|
| **Panel** | The server, its API version; "update the panel" when it is too old. |
| **Status** | **Reachable**, **Unreachable** or **Disabled in WHMCS**. |
| **Latency** | How fast the panel answered. |
| **Key** | **WHMCS preset**, or what is missing ("missing: …") or too much ("1 scope too many"). |
| **Allowed IPs** | The key's allow-list, or "any address". |
| **Credits** | The balance against the alert threshold, or "not billed in credits". |
| **Last error** | The last failed call, or "none in 7 days". |

**Test** asks a panel again: "{panel} answered in {ms} ms." **Add panel** opens
WHMCS' server list; for a second panel, the wizard is easier (step 2). Below: the open mismatches and **Recent
activity**.

### Reconciliation

The reconciliation compares WHMCS' services with the panel's lines, through
the `external_ref` and the service's **Line ID**. It runs on **Run now** and,
if switched on in **Settings**, daily on WHMCS' cron, which e-mails a summary
when something is off ("IPTV OS: {n} mismatches between WHMCS and the
panel").

| Problem | What it means | Fix |
|---|---|---|
| **No line** | A live service has no line in the panel. | **Re-link** to a line of the same username, else **Create in panel** (charges credits). |
| **No service** | A line is linked to a WHMCS service that does not exist, or that is on another WHMCS server. | **Import** |
| **Link** | The saved line has no link, or another service's. | **Re-link** / **Sync** |
| **Status** | Suspended in WHMCS but active in the panel, or the other way round; a Terminated, Cancelled or Fraud service whose line is still active; an active service whose line is banned. | **Suspend in panel** / **Unsuspend in panel**; WHMCS keeps its status. A banned line has no automatic fix: check it, then **Mark reviewed**. |
| **Expiry** | The panel's expiry differs from the due date by more than the tolerance. | **Renew in panel** when the line ends first; once per paid invoice. |
| **Package** | The line has another package than the product. | **Change package** (an upgrade is pro-rated). |
| **Panel charge on WHMCS line** | The panel took an order on a line WHMCS bills. | None: check the order in the panel, then **Mark reviewed**. |

Fixes that may charge credits ask first, e.g. "Create a new line in the panel
for service #{service}? This charges the package's credits." **Fix selected**
runs one kind of fix on many rows ("they must all have the same fix");
**Mark selected reviewed** hides rows you have checked. **Show reviewed**
brings them back.

Below the mismatches is the list **Services** with the bulk actions **Sync
from panel**, **Resend welcome e-mail** and **Reset password** (**Apply to
selected**).

### Import

![IPTV OS Manager: Import, the plan of a dry run](/whmcs/manager-import-dry-run.png)

**Import lines from a panel**: "Brings the panel's existing lines into WHMCS as
services, without invoices, e-mails or charges. A dry run shows the plan
first." This is how you move customers you already have in the panel to
WHMCS.

- The client is matched by the e-mail of the line's customer account, or the
  first address in its notes. **Create a client for an e-mail WHMCS does not
  know** makes new clients; **Lines without an e-mail go to client** takes a
  client ID (empty = skip them).
- The product is the module's product that sells the line's package. For
  **Lines whose package has no product**, choose **Skip them** or one of the
  module's products.
- Restream lines are skipped: "restream lines are not provisioned by the
  module".

Click **Dry run**, check the plan (**Planned**, **Skipped** with the reason),
then **Import {n} lines**. The import runs 25 lines per request: "Keep this
page open until the import is done." **Discard plan** throws the plan away.

WHMCS' own **Server Sync** (System Settings › Servers › the server › Sync)
works too: it matches lines by username, and the reconciliation then re-links
them.

### Activity

Every module call, fix, import and sign-in link, searchable by service number,
idempotency key or error code, by action, result, panel and day, and as CSV.
Messages are masked as in the module log. Besides this, every call also goes
to WHMCS' **System Logs › Module Log** (when it is switched on), with the API
key, line passwords and MAG portal addresses masked.

### Settings

![IPTV OS Manager: Settings](/whmcs/manager-settings.png)

| Group | Settings |
|---|---|
| **Products and client area** | **Username of new lines** and **Line type** (the defaults of new products), **Keep the package list (minutes)**, **Language of the client area** (**The client's own language** or a fixed one). |
| **Alerts and reconciliation** | **Low-credit alert below**, **Alerts go to**, **Reconciliation** (**Daily on the WHMCS cron** or **Only by hand**), **Expiry tolerance (days)**. |
| **Who may do what** | **May run fixes, bulk actions and Open in panel**, **May import lines**: "Full Administrators always may." |

Only Full Administrators change these settings.

### Widget and service tab

![The IPTV OS widget on the WHMCS admin home](/whmcs/admin-widget.png)

The **IPTV OS** widget on the WHMCS admin home shows the credits per panel,
open mismatches, failed calls today, the last error and the update notice.

The service's tab in WHMCS shows the panel line (id, username, type), its
live status, expiry, package and connections and the panel's API version.
With IPTV OS Manager active it also shows whether the service is **In sync**,
and the actions **Reset password** and **Resend welcome e-mail**.

![The service tab in WHMCS with the panel line](/whmcs/service-tab.png)

**Open in panel** signs you in to the panel "with a one-time link that is
valid for 60 seconds", if the key has the scope `panel:login` and your admin
role may run fixes. Without the scope the button stays a plain link, and only
if the server's **Username** holds the panel's access code (section 5). If the
account's reseller group requires two-factor sign-in, the link opens the panel
only once the account has set it up in its own sign-in; before that the panel
shows how to.

---

## 10. Updates and roll back

The module learns about new versions **from the panel it is connected to**,
never from iptv-os.com: your panel tells which module version it ships, so a
module is never newer than its panel. IPTV OS Manager asks each panel at most
every 12 hours.

**Where it shows:** a banner on **Addons › IPTV OS Manager** ("IPTV OS module
{new} is available (you have {have}).") with **What's new**, the **IPTV OS**
widget, the row **Module update** on the service tab, and a failed **Test
Connection**. With **E-mail about new versions** on, WHMCS' daily cron e-mails
the admins once per version.

**One click:** **Update to {new}**: "Both module folders are backed up first,
and you can roll back." Only a Full Administrator can do it. The addon:

1. downloads the zip from your panel's own address,
2. takes it only if the IPTV OS release signature and the SHA-256 checksum
   match,
3. unpacks it into the two module folders only and keeps the old folders as
   the backup,
4. updates the addon's tables and shows the result: "The IPTV OS module was
   updated from {from} to {to}."

![After the one-click update, with Roll back](/whmcs/update-done.png)

If a step fails, it puts back what it changed: "The update did not run:
{reason}. The module is unchanged."

**Roll back to {from}** is in the result, and later in the status table at
the bottom of IPTV OS Manager's pages, in the row **Backup** ("version {version},
from {at}"). "Roll back puts back both module folders as they were before the
update. The addon's tables stay as they are; the older version works with
them." Only the newest backup is kept.

**By hand:** if this WHMCS cannot update by one click, the banner says why
("This WHMCS cannot update by one click:"), e.g. "PHP cannot write to …", "this
PHP cannot check the release signature (it needs PHP's sodium extension)" or
"only a Full Administrator may update the module". Below, under **Update by
hand**, are the steps:

1. In the panel, open **My Account › API keys › WHMCS module** and download
   the zip.
2. Check that its SHA-256 is the one the banner shows.
3. Back up the folders `modules/servers/iptvos` and `modules/addons/iptvos`.
4. Unpack the zip into the WHMCS folder and replace the files.
5. Open **Addons › IPTV OS Manager**: WHMCS then updates the addon's tables.

**Update your panel first:** a new module version that needs a newer panel
is shown but not installed: "IPTV OS module {new} needs panel API v{need}, but
your panel speaks v{api}: update your panel first." Panel updates:
[Backups & updates](./backups-and-updates.md).

---

## 11. Client area and welcome e-mail

![The client area (Twenty-One): Your TV access and Set up your device](/whmcs/client-area.png)

On the service's page in the WHMCS client area, the customer sees **Your TV
access** in two cards.

**The summary:** the state (**Active**, **Trial**, **Suspended**, **Blocked**,
**Expired**), the package, the expiry with "in N days" and a bar of the term
used (amber in the last 7 days, red once expired), and the connections. The
buttons lead to WHMCS' own pages: **Renew** (for an active service with a
recurring cycle), **Upgrade** (when the product has upgrades), and **Pay
invoice** instead of Renew when an invoice is open.

**Set up your device:** tabs with the access details for each device:

| Tab | What it holds |
|---|---|
| **Smart TV / IPTV apps** | The Xtream login: server, username, password, with steps. |
| **M3U** | The M3U Plus and M3U links. |
| **Android & iOS** | The login and a QR code for the player app. |
| **Enigma2** | The install command and the playlist link. |
| **MAG** (MAG products only) | The portal URL and the MAC address on file. |

Every value has a copy button, the password has **Show** / **Hide**, and the
QR code is made inside WHMCS; no outside service sees the login. While the
line is suspended or expired, a notice takes the place of the access details,
e.g. "This service is paused." with **View invoice**, or "Your service has
expired." with **Renew now**. **Reset password** in the menu gives the line a
new password.

By default the client area has no IPTV OS name (**Powered by IPTV OS**,
section 3). It looks the same on the themes
Twenty-One, Six and Nexus, in light and dark, and on a phone. It takes the
theme's accent colour; for Six, set **Client area accent colour** (section 3).
The texts come in English, German, Turkish, French and Spanish and follow the
client's WHMCS language, unless **Language of the client area** fixes one.
You can restyle the template `modules/servers/iptvos/templates/overview.tpl`;
an update overwrites it, so keep a copy.

**The welcome e-mail** "IPTV access details" (step 4) has the subject "Your TV
access details". It gives the server and username and points to the client
area for the password, the playlist links and the QR code.

---

## 12. Storefront: buy in WHMCS

Your storefront can send buyers to your WHMCS cart instead of the panel's
checkout. WHMCS then takes the payment and creates the line through the API as
above. The wizard sets this up in step 5. By hand: in the storefront editor,
tab **Legal & support**, card **Sell through another shop**, switch on
**External shop (e.g. WHMCS)**, enter each plan's order link (e.g.
`https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly`) and
as **Renew address** your WHMCS client area (e.g.
`https://billing.example.com/clientarea.php?action=services`).

All the settings are in the chapter
[Shop, payments & newsletter](./shop-and-payments.md#sell-through-another-shop-e-g-whmcs).

### Who takes the money: panel or WHMCS

One place bills a line, never two:

- **The storefront:** a storefront with **External shop (e.g. WHMCS)** switched
  on is billed by WHMCS alone. Its checkout sells nothing, and the panel takes
  no renewals, plan changes, extra connections, restream orders or coupons for
  its lines. If such a payment is tried anyway, the panel refuses it: "This is
  paid in our billing area, not here."
- **The line:** a line WHMCS created (it carries an `external_ref`) is never
  charged by the panel, whichever storefront it belongs to. Its account page
  links to the shop instead. If the panel took an order on such a line anyway,
  the reconciliation shows it as **Panel charge on WHMCS line** (section 9).

What your customers see depends on the switch **Customers may sign in to the
panel (read-only)** (in the wizard: **Customer sign-in on the panel**):

| Switch | What customers see |
|---|---|
| **On** (the default; **Read-only**) | They sign in as before and see their lines, access data and devices, change their password and open tickets. Instead of the renewal, the account shows the card **Renew and manage**: "This line is billed in our shop. Renew it, change the plan or add connections there." The button **Manage in your shop** opens your WHMCS client area. |
| **Off** | Sign-in, sign-up, e-mail verification, forgot password and reset password are all refused: "Please sign in to our billing area to manage your service." The button **Go to the billing area** opens your WHMCS client area. Sessions that are still open end. |

The address of the WHMCS client area is the storefront's **Renew address**. It
is required as soon as the storefront sells through WHMCS.

Free trials:

- With the sign-in **on**, the free trials can stay on the panel: **Keep free
  trials on the panel**. The trial is requested in the storefront and the line
  is created at once.
- With the sign-in **off**, the panel offers no free trials, because a trial
  needs a customer account on the panel. **Keep free trials on the panel** then
  goes off, and the editor and the API refuse to switch it back on. Offer the
  trial in WHMCS instead, as a trial product: the storefront's trial button
  links to the trial package's address in your shop.
- A trial line stays its own line. When the customer then buys in WHMCS, WHMCS
  creates a new line through the API (section 6); the trial line does not turn
  into the bought line.

Orders that were placed in the panel's checkout before the switch stay open;
nothing is cancelled. Customers see "No longer paid here" instead of **Pay
now**. When you switch a storefront over, the editor tells you how many such
orders there are.

A setup program can read and set the same values through the API:
`GET` / `PUT /api/v1/storefront/external-urls` with `renew_url`,
`panel_trials`, `panel_login` (`readonly` or `off`) and the number of open
checkout orders (`open_orders`). `panel_login: off` together with
`panel_trials: true` is refused.

---

## 13. Switching the API on and off

| Where | Switch | Effect |
|---|---|---|
| **Settings › General** (team) | **Resellers may use the API** | "Resellers and sub-resellers can create API keys, for example to connect WHMCS. Off: their keys stop working; team keys keep working. Each account can also be switched off on its own." On by default. |
| **Permissions & Prices** of a reseller, or its reseller group | **API keys** | "Uses the API with its own keys (also needs Settings › General › Resellers may use the API)." Off: its keys and the keys of every account below it stop working; an account never has more than the account above it. |
| **Shop › Storefronts**, **Resellers' storefronts** (team) | **Resellers may sell through another shop** | Reseller storefronts may link to their own shop. Off: their plans use the checkout again. |

The team and the account directly above set the permission **API keys** (as
**Own value** or through the group); nobody switches their own account. Team
keys always work.

A switched-off API does not delete any keys. Switched back on, they work again.

---

## 14. The API for your own programs

The full reference is in the panel: **API documentation** on the **API keys**
card opens the page `/api-docs`. At the top it lists the **Reseller API v1**,
read from its OpenAPI file, with each endpoint's scope, body, error codes and a
curl example. The file itself can be downloaded there and is served at
`/api/v1/openapi.json`. The endpoint descriptions are in English. Below it, the **Panel API** is described: "The panel's
own API under /api/admin. It changes with the panel; billing systems are better
served by the Reseller API v1."

The essentials:

- Authentication: `Authorization: Bearer ipk_…`. At most 300 requests per
  minute and key. Every answer says where the key stands: `X-RateLimit-Limit`,
  `X-RateLimit-Remaining` and `X-RateLimit-Reset` (seconds until the minute is
  over). Beyond the limit the answer is 429 with `Retry-After`, the seconds to
  wait.
- "v1 does not change: unknown fields in a request are ignored, errors carry a
  stable code, and anything incompatible comes as a new version."
- Send an `Idempotency-Key` header with every write (section 8). The same key
  with a different body is refused (`idempotency_key_reused`). The panel keeps
  the first answer encrypted and repeats it only for the API key that made the
  call; another key of the account gets 200 with `"idempotent_replay": "other_key"`:
  the call is done and is not run again.
- `GET /api/v1/ping` tells you the account, role, credits, the key's scopes,
  the panel version and `api_version`, the key's allow-list and the address
  the panel saw you call from, and the WHMCS module this panel ships
  (`whmcs_module`).

Endpoints:

| Endpoint | Scope | What it does |
|---|---|---|
| `ping` | – | Who the key is (see above). |
| `packages`, `credits` | `packages:read`, `credits:read` | The packages and the credit balance. |
| `lines` | `lines:read` / `lines:write` | Find lines (by `external_ref` or `username`), create a line. |
| `lines/{id}` | `lines:read` / `lines:write` | Read, delete. |
| `lines/{id}/suspend`, `/unsuspend`, `/renew`, `/change-package`, `/password` | `lines:write` | As in section 6. `renew` answers with the line and `charged`, the credits taken; a line that never expires is refused with `line_never_expires`. |
| `addons`, `lines/{id}/addons`, `lines/{id}/addons/{addon}` | `packages:read`, `lines:read` / `lines:write` | The add-ons the key's account may sell; what a line has and can get, with the price for the days it still runs; add (`addon_ids`) and remove. A line's add-ons are renewed with it: `renew` names their price apart as `addons_charged`, on top of `charged`. To renew without them send `addon_ids: []`, or the ids to renew. Chapter [Packages](./packages.md), section 7. |
| `lines/{id}/extend` | `lines:write` | Adds `days` (1–3660) without a package and without a charge: for the team and for resellers on an unlimited plan. Everybody else renews with a package. |
| `lines/{id}/access` | `lines:read` | The access details. |
| `lines/{id}/external-ref` | `lines:write` | Links a line to another service, without charging. |
| `lines/panel-orders` | `lines:read` | The panel's pending and paid orders on lines with an `external_ref` (for the reconciliation). |
| `storefront/external-urls` | `storefront:write` | Reads and sets the storefront's shop links (section 12). |
| `sso` | `panel:login` | A one-time sign-in link to the panel, valid 60 seconds. |
| `whmcs-module/download` | `lines:read` | The module zip this panel ships. |
| `lines/{id}/activity` | `lines:read` | The addresses the line was used from: IP, country, player, first and last time (at most 200). |
| `connections` | `account:read` | Who watches now: line, channel or title, IP, country, server. `?line_id=` for one line. |
| `connections/{id}` | `account:admin` | `DELETE` ends a connection; the player may connect again. |
| `channels` | `account:read` | The live channels, a page at a time: name, number in the apps, category, EPG id, catch-up days. Filters `category` and `search`. For the team also `state` and `viewers`, with the filter `status`. |
| `bouquets`, `categories` | `account:read` | The bouquets and the categories with how much is in them. |
| `titles` | `account:read` | Movies and series, a page at a time. Filters `type` (`movie`, `series`), `search`, `category` and `updated_since` (what is new since then). |
| `stats` | `account:read` | Lines (active, trial, expired, suspended, online) and viewers now; for the team also the channels by state. |
| `servers` | `account:read` | The team only: each stream server with its state, viewers, load, bandwidth, version and problems, without addresses. |
| `resellers` | `account:read` / `account:admin` | List the reseller accounts below you (`parent_id`, `username`, pages with `after`), open one. |
| `resellers/{id}` | `account:read` / `account:admin` | Read; `PATCH` changes `disabled` (no sign-in), `lines_paused`, `group_id`, `company`, `notes` (the team's), `parent_notes` (a reseller's own; each reads only its own). |
| `resellers/{id}/credits` | `account:admin` | `amount` above 0 hands down your credits, below 0 takes them back (at most the balance), with a `note`. |
| `resellers/{id}/prices` | `account:read` / `account:admin` | The account's price per package; `PUT` replaces them all (at least 0.1 credit each). |

**Channels and titles through the API.** The team gets everything. A reseller
gets what its lines may contain: the bouquets of the packages it may sell, and
those of its lines and of the lines below it. A package or line without bouquets
contains everything. Source addresses, providers and servers are in none of the
answers, and how a channel does is for the team only (`status` is refused with
`forbidden`). A staff account needs the right of the area: **Channels**,
**Movies & series** or **Servers**. The pages work as with `lines`: `limit` up
to 500, and `next_after` of one page is `after` of the next.

**Resellers through the API.** The same rules as in the panel: a reseller sees
its whole tree, but changes only the accounts directly below it (`direct` in
the answer), opens accounts only when its group may (`create_resellers_off`)
and only in the groups its group may open (`group_not_allowed`). The team sees
and changes every reseller account; a staff account needs the right
**Resellers**. Settings, backups, updates, moving Main and security are not in
the API: they need a signed-in session.

Error codes:

| Group | Codes |
|---|---|
| Key and access | `unauthorized`, `key_expired`, `forbidden`, `scope_missing`, `ip_not_allowed`, `api_disabled`, `rate_limited` |
| Request | `bad_request`, `not_found`, `conflict`, `idempotency_key_invalid`, `idempotency_key_reused`, `idempotency_in_progress` |
| Lines and credits | `insufficient_credits`, `package_disabled`, `package_not_allowed`, `delete_lines_off`, `line_banned`, `line_never_expires`, `username_taken`, `mac_taken`, `external_ref_taken`, `trials_off`, `trial_limit`, `trial_min_credits`, `restrictions_off`, `plan_overdue`, `plan_line_limit`, `maintenance_read_only` |
| Resellers | `account_exists`, `create_resellers_off`, `group_not_allowed`, `group_not_found`, `email_disabled` (no password and the panel sends no e-mail), `invalid_amount`, `price_too_low`, `lines_paused_by_team` |
| Panel | `internal_error`, `public_url_missing` (no PUBLIC_URL for the sign-in link of `sso`), `stream_server_unavailable` |

**Webhooks** for billing systems: besides `line.updated`, the panel sends
`line.suspended` and `line.unsuspended`, and `credits.low` when the balance
falls below the alert threshold after a line charge (section 7). Line events
carry the `external_ref`. In `order.*` events and in the `order` of a line
event, an account without the permission **See line passwords** gets the
order number (the first eight characters) instead of the reference of an
order of a new line. For a helpdesk or a monitoring system there are
`ticket.created` and `ticket.answered`, and for the team `channel.down`,
`channel.up`, `server.down` and `server.up`. Setting up webhooks:
[Team & account](./team-and-account.md#_6-7-webhooks).

---

### Monitoring with Prometheus

`GET /api/admin/engine/metrics` gives the state of all stream servers and
channels in the format Prometheus and Grafana read. The panel answers from the
reports it already has; your stream servers open no port for it. Use a key that
only reads, made by an account of your team, and store it in the file named
below:

```yaml
scrape_configs:
  - job_name: iptvos
    scheme: https
    metrics_path: /api/admin/engine/metrics
    authorization:
      credentials_file: /etc/prometheus/iptvos.key
    static_configs:
      - targets: ["panel.muster-tv.example"]
```

Per server there are, among others, `iptvos_server_up`, viewers, running
channels, data sent, the use of processor, memory and disk, and the number of
problems; per channel `iptvos_channel_up` and its viewers. Channels nobody
watches are only counted. With very many running channels, add
`params: {channels: ["0"]}` to leave the single channels out.

### Messages over the picture, for apps of your own

An app that plays live channels can draw the [on-screen
messages](./lines.md) itself, as the web player does. It asks with the login of
the line, a few seconds after a channel starts and then once a minute:

```
GET /api/line/cards?username=…&password=…&channel=<id of the channel>
{"card": {"id": 4, "text": "Maintenance on Sunday", "seconds": 10, "position": "bottom"}}
```

`card` is `null` when there is nothing to show. With a renewal address there is
also `address`. `position` is `bottom`, `top`, `center`, `bottom-left`,
`bottom-right`, `top-left` or `top-right`. A message is handed out once and then
counts as seen. Ask only if the app shows it: while a line's app asks, the
stream servers put no message into that line's picture, except for
announcements for chosen servers.

## 15. Who may do what?

In the panel:

| Action | Team | Reseller |
|---|---|---|
| Create API keys with scopes and IP allow-list | ✓ | ✓ (with the permission **API keys**) |
| Connect WHMCS | ✓ (lines are free) | ✓ (pays its price in credits) |
| **Low credit alert** | – | ✓ |
| **Resellers may use the API** | Owner and Admin, Staff with **Settings** edit | – |
| Permission **API keys** of an account | ✓ (not Viewer; Staff with **Resellers** on **Edit**) | for the accounts directly below it |
| **Resellers may sell through another shop** | Owner and Admin, Staff with **Storefronts** or **Payments** on **Edit** | – |

A key never has more permissions than its account: a reseller's key only sees and
changes that reseller's lines.

In WHMCS:

| Action | Who |
|---|---|
| Open IPTV OS Manager | The admin roles ticked under **Access Control** |
| Run the setup wizard, change **Settings**, update and roll back the module | Full Administrators |
| Run fixes and bulk actions, **Run now**, **Test**, **Mark reviewed**, **Open in panel** | Full Administrators and the roles under **May run fixes, bulk actions and Open in panel** |
| Import lines | Full Administrators and the roles under **May import lines** |

Every action in IPTV OS Manager is protected by WHMCS' form token: "The form
has expired. Open the page again and repeat the action."

---

## 16. Troubleshooting and frequently asked questions

**IPTV OS Manager does not activate.**
WHMCS or PHP is too old: "The IPTV OS module needs WHMCS 9.0 or newer; this is
WHMCS {version}." or "The IPTV OS module needs PHP 8.2 or newer; this server
runs PHP {version}." Update WHMCS to 9.0 or 9.1, PHP to 8.2, 8.3 or 8.4.

**Test Connection says "Update your panel first".**
The panel's API is older than the module needs. Update the panel, or use the
module the panel offers (**My Account › API keys › WHMCS module**).

**Test Connection or the wizard says the key lacks scopes.**
The key was created with **Read only** or a **Custom** choice without the line
scopes. Open **Edit key** in the panel and choose **WHMCS / provisioning**, or
create a new key with it.

**Every order fails with "This API key may not be used from …".**
WHMCS calls from an address that is not on the key's list. Add the address
shown to **Allowed IP addresses**, or check it in the wizard's step 1
(**Check allow-list**). The refused calls are in the panel's audit log.

**Orders fail with "The API is switched off for this account."**
The operator's setting **Resellers may use the API** or the permission **API
keys** of your account or of an account above you is off (section 13).

**The wizard cannot switch the storefront to WHMCS.**
Either the key lacks `storefront:write` (add it with **Edit key**) or WHMCS'
**System URL** is not an https address (**System Settings › General
Settings**).

**Run test order is off.**
The panel has no free trial package for this account. Create one (see
[Packages](./packages.md)) or skip the test.

**A renewal failed with `insufficient_credits`.**
Top up your credits and run **Renew** in the service again. Because the
renewal is tied to the paid invoice, it runs exactly once, even if you click
several times.

**I deleted a line in the panel by hand. What does WHMCS do?**
**Renew** or **Suspend** then fail, and **Terminate** counts the missing line
as done. The reconciliation shows the service as **No line**: **Create in
panel** makes a new line (charges credits).

**The reconciliation shows "Panel charge on WHMCS line".**
Someone paid in the panel for a line WHMCS bills, e.g. an order from before
the storefront was switched. Check the order in the panel, refund it there if
needed, then **Mark reviewed**.

**The one-click update did not run.**
The message says why, e.g. "the release signature does not match the IPTV OS
release key" or "the download does not have the signed SHA-256". The module is
unchanged. Do not install that zip by hand; ask the panel's team.

**Does an upgrade change the expiry date?**
No. Only **Renew** adds days. **Change Package** only charges the difference
for the remaining time.

**What is not in this version?**
Adult content and extra connections as configurable options: the Reseller
API v1 has no field for them yet.

**Can I use the API without WHMCS?**
Yes. Every billing system or script can use the Reseller API v1 with the same
key; the reference is on `/api-docs` (section 14).
