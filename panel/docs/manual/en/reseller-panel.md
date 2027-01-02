---
description: "The IPTV OS reseller panel from a reseller's side: buy and sell credits, create lines, look after the accounts below you, their permissions and prices, and tickets."
---

# The reseller panel

This chapter is for **resellers**, at every level of the tree. It shows the
reseller panel as you see it as a reseller, with one running example: you are
the reseller `kanalwerk`, buy credits from the account above you,
`muster-media`, sell lines and give credits to your sub-reseller
`kanalwerk-ost`.

If you run the panel and want to create and manage resellers, read the chapter
[Resellers and Credits](./resellers-and-credits.md).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Credits** | Your balance. You pay for new lines and extensions with it. |
| **Package** | The template for a line: duration, connections and channels. The operator creates the packages. |
| **Price** | What a line of a package costs you, in credits. The account above you sets it; without one you pay the package's credits. |
| **Group** | Your reseller group, e.g. **Reseller**. It gives your permissions: whether you may create sub-resellers and in which groups, which packages you sell, test lines, own brand, API keys, deleting lines. |
| **Line** | A customer's account. |
| **Account above you** | The account directly above you; at the top level the operator. You get credits and prices from there and escalate tickets there. |
| **Accounts below you** | Your sub-resellers and theirs, at any depth. You see all of them; you manage the ones directly below you. |

The short version:

> **Credits and prices come from above, lines go to your customers, credits
> and prices you pass on below.**

---

## 2. Signing in

The reseller panel has its own address, e.g.
`https://panel.example.com/<code>/login`. You get the exact link from your
provider. You sign in with **Username or e-mail** and password, or with **Sign in
with a passkey**. **Forgot password?** sends you a link by e-mail.

- With a reseller account you can only sign in to the reseller panel, not to
  the operator's admin panel. In the wrong panel you get the same message as
  for a wrong password: "Invalid username or password."
- If you have no account yet and the operator allows it, you can sign up
  yourself with **Register as reseller**. You then become a top-level reseller
  with the operator, in the group it chose for new sign-ups.

- If your group requires two-factor sign-in, you see **Set up two-factor
  sign-in** after signing in: "Your account needs a second step at sign-in
  before you can use the panel: an authenticator app or a passkey." Choose
  **Enable 2FA** or **Passkeys**, keep the recovery codes, and the panel opens.
  Until then nothing else works. API keys you already have keep working. If
  you came from your billing system (**Open in panel**), the page says "This
  sign-in came from your billing system and cannot set it up.": sign out, sign
  in here with your user name and password, set it up, and the billing system
  opens the panel as before. While your group requires it you cannot remove
  your last second step.

At the top right you always see your balance (**Credits**); a click opens
**My Account**.

Above the pages you may see a **Notice** from your provider. **Dismiss** hides
it for you, if your provider allows that; a changed text is shown again.
During a maintenance your provider can leave the panel open for reading only:
"During this maintenance you can look at everything, but changes are not
possible." Every change, also with an API key, is then refused with
"Maintenance is in progress: nothing can be changed right now. Please try
again later."

---

## 3. The menu

Which entries you see depends on your permissions:

| Entry | Who sees it |
|---|---|
| **Dashboard** | everyone |
| **Lines** | everyone |
| **Sub-Resellers** | with the permission **Create sub-resellers** |
| **Buy Credits** | everyone |
| **Orders** | everyone (the orders of your sales; confirm manual payments here) |
| **Sell credits** | with **Create sub-resellers** (credit packs for the accounts below you and your storefronts) |
| **Sales & payment** | without **Create sub-resellers** (payment setup for your storefronts only) |
| **Storefronts** (BETA) | everyone |
| **Reseller Reports** | everyone |
| **Live Connections** | everyone |
| **Tickets** | everyone |
| **Requests** | everyone |
| **Problem Reports** | everyone |
| **Renewal reminder** | with the permission **Own renewal reminder** (your text and address in the reminder your lines see on the screen before they end; without an address of yours they see none, unless the operator shows its own; whether and when it is shown is set by the operator) |
| **My Account** (at the foot of the menu: your name) | everyone |

---

## 4. The dashboard

At the top it says "Welcome back, kanalwerk", with the button **New line**.
Below are four tiles:

| Tile | Content |
|---|---|
| **Credits** | Your balance. Credits pay for new lines and extensions. |
| **Active lines** | Running lines, below them total, expired and test lines. |
| **Viewers now** | How many of your customers are watching right now. |
| **Sub-Resellers** or **Expiring within 7 days** | If you may create sub-resellers: the number of accounts below you, a click opens the list. Otherwise: lines that expire in the next 7 days. |

Below that the card **Expiring within 7 days** ("Extend these lines before your
customers lose access.") and **Recent connections**. **Extend** in a row opens
the extension of that line, **View all** the list **Due for renewal** under
**Lines**, where you can also renew many lines at once. The daily reminder by
e-mail links to the same list.

If you have an unlimited plan (section 10) and the fee is not paid, the
dashboard shows a note: "Your plan is not paid" or "Your lines are stopped". If
the plan of an account above you is not paid, it says "Your provider's plan is
not paid" or "Your lines are paused".

---

## 5. The example: from credits to the first line

### Step 1 – Buy credits

1. **Buy Credits**. You always buy from the account directly above you, here
   from `muster-media`. Top-level resellers buy from the operator.
2. If your provider offers several, choose under **Payment**: **11Pay**
   or **Manual / bank transfer**.
3. If you have a coupon, enter it under **Code** and click **Apply**.
4. Pick a credit pack, e.g. `100 credits`, and click **Pay with 11Pay**
   or **Order (pay by transfer)**.
5. **My orders** shows the status. For a bank transfer it says "Waiting for your
   payment (reference …)" with the payment details.

After the payment (for a bank transfer: once your provider confirms it) the
credits are in your balance.

If it says "Buying credits is not open", your provider does not sell credits
through the panel. You then get them from it directly, e.g. after a bank
transfer, and it books them for you.

### Step 2 – Create a line

1. **Lines › New line**.
2. **Package**: required. The list shows the packages you may sell, with
   duration, connections and your price, e.g. "Germany · 1 month — 30 days ·
   2 conn. · 1 credits". Duration, connections and devices come from the
   package; you cannot change them.
3. **Bouquets**: the package's bouquets, all ticked. Untick one to leave it out
   of this line (e.g. adult channels); at least one stays ticked ("Keep at least
   one bouquet of the package ticked."). Bouquets outside the package cannot be
   added. If the package has none, the card says "This package has no bouquets:
   the line sees every channel, movie and series."
4. **Account**: the customer's username and password, optionally notes.
5. **Subscription**: status (**Active** / **Disabled**) and **Language**.
6. Optionally **Adult content** and **Restrict access** (IPs, countries, apps,
   **ISP lock**).
7. At the bottom it shows **Cost**: "1 credits · Balance afterwards: 99". Click
   **Create**.

If your balance is not enough, the line cannot be saved ("Not enough
credits."). If the package is free, it says "This package is free – no credits
are charged." If you see no package, ask the account above you to allow you
one (permission **Packages**).

Under **Edit** you can untick and tick the bouquets of the line's package again
in the same way. A renewal with the same package keeps your choice; a bouquet your
provider adds to the package later is given to the line, one it removes is
taken away.

Two permissions can narrow this form. Without **See line passwords** the
password field says "Shown once after saving; your account cannot read it
later.", and after saving you see it one time ("Copy the password now. It is
not shown again."); **Access** then shows **Password hidden** with the server
and the username only, and **View as customer** opens the customer area
without the password and the links that contain it. To hand a line out again,
set a new password under **Edit**. Without **Change line restrictions** the
card **Restrict access** says "Your account cannot change a line's
restrictions. The ones that are set stay as they are."

You hand out the access with **Access** in the row (playlist link, Xtream Codes
login, QR code). The links start with your DNS or the one of your provider
(section 9). Everything else about lines is in the chapter
[Lines](./lines.md), section "What resellers see differently".

### Step 3 – Extend, test lines, delete

- **Extend**: pick a package. It costs your price again; a bigger package than
  the line has also costs the difference for the time left. You see the total
  before you confirm. Trial packages cannot be used to extend.
- **Change package…**: another package without extending. A bigger one costs the
  difference for the time left, a smaller one is free and gives nothing back.
- **Test line**: a line from a trial package. The card shows **Test lines
  today** and **Running test lines** with your limits. How many you may create
  comes from your permissions (**Test lines per day**, **Running test lines at
  most**), set by the account above you or the operator. A test line you delete
  or extend with a normal package still counts for the day it was created.
  Your group can also ask for a least balance: "Test lines need a balance of at
  least {n} credits. Top up your credits first."
- **New MAG line**: for MAG set-top boxes, also from a package.
- **Delete**: if you delete a line shortly after creating or extending it, you
  get the credits back. The dialog says how many, e.g. "1 credits go back to the
  account (charged less than 30 minutes ago)." Later there is nothing back.
  You delete lines only with the permission **Delete lines**.

The list shows your own lines **and** those of all accounts below you. If you
select several, you can **Activate**, **Deactivate**, **Extend**, allow **18+**
or **Delete** them together. A single line is deactivated or activated in its
**Actions** menu.

### Step 4 – Create a sub-reseller, set its prices and give it credits

Only with the permission **Create sub-resellers**:

1. **Sub-Resellers › New sub-reseller**.
2. **Group**: one of the groups you may create sub-resellers in (permission
   **Groups of its sub-resellers**), here **Subreseller**. With only one group
   it is preset. If there is none: "There is no group you may create accounts
   in."
3. **Username**: `kanalwerk-ost`. The account can change it later under **My
   Account**.
4. **Access**: **Send invitation** (e-mail with a link, valid 72 h) or **Set
   password now** (at least 10 characters).
5. **E-mail**, optionally **Company** and **Notes** (the account does not see them).
6. **Send invitation** or **Create**.

If your group sets a **Fee for a sub-reseller**, the form says so before you
create the account: "Creating this account costs {n} credits, charged once.
Balance afterwards: {after}." The fee is booked together with the account
(**Sub-reseller created** in your credit history); with too few credits no
account is created.

The new account is always directly below you. Then open **Actions ›
Permissions & Prices** in its row:

- **Group**: you can move it to another of your sub-reseller groups.
- **Permissions**: each row shows the group's value and what the account ends
  up with (**Effective**). **Own value** sets a value for this account only,
  e.g. **Test lines per day** `2`. The account never gets more than you have:
  give it more than you have and the row shows **Limited by kanalwerk**.
  "Two-factor sign-in, the credits for test lines and the fee for a
  sub-reseller can be set higher here than in the group. Only the panel's team
  can set them lower."
- **Prices**: for each package you may sell: **Package credits**, **kanalwerk
  pays** (your own price) and **Price for kanalwerk-ost**. Empty = the
  package's credits. What you set here is what `kanalwerk-ost` pays per line; the
  difference to your own price is your margin. A price below your own is
  allowed; the row then says "Below what kanalwerk pays: each line loses {n}
  credits".
- **Save**.

Then in the row **Actions › Transfer credits**:

1. At the top you see **Balance of kanalwerk-ost** and **Your balance**.
2. **Give** is selected.
3. **Amount**: `20` (at least 1). The credits come off your balance.
4. Optionally **Note** and **Money received (optional)** if it paid you in cash
   or by bank transfer, in your own **Currency** (section 6).
5. **Transfer**.

To take credits back, e.g. because the account has not paid for them, choose
**Take back** in the same dialog:

1. **Amount**: at most the account's balance ("At most kanalwerk-ost's balance
   (20)."). Its balance never goes below 0.
2. **Note**, e.g. `not paid`.
3. **Take back**. The panel says "5 credits taken back from kanalwerk-ost."

The credits go back onto your balance. Both credit histories show the booking
with the note and who made it: yours **Taken back from kanalwerk-ost**, the
account's **Taken back by {name}** with your name. You can take credits back only from the
accounts directly below you, as with giving.

Below is the account's **Credit history**.

Other actions in the row: **Edit**, **Permissions & Prices**, **Sign in as
kanalwerk-ost** (you see its panel; **Back to my account** takes you back),
**Send invitation**, **Reset 2FA**, **Pause all lines**, **Disable account** and
**Delete**. **Pause all lines** stops every line of the account and of the
accounts below it, for example while it has not paid; **Resume all lines**
switches them back on at once. Under **Edit** you change **Company** and
**Notes**. The account does not see your notes. They are kept apart from those
of the operator's team, which you do not see. Whether it may set its own brand
and DNS, use API keys or create test lines are its permissions
(**Permissions & Prices**).

You manage only the accounts **directly** below you. You see the whole tree
below you (**Tree** view), with the lines, connections, reports and tickets of
every level, and you can open the **Permissions & Prices** of a deeper account
to read them; only its own account above and the operator change them. What
deleting and disabling do is explained in the chapter
[Resellers and Credits](./resellers-and-credits.md), section 7.

---

## 6. Selling credits

**Sell credits** (accounts that may create sub-resellers) sets up how the
accounts below you buy credits from you. On payment the credits go from your balance to the
buyer, so you can only sell credits you have. At the top the page shows
"{n} credits to sell".

| Tab | Content |
|---|---|
| **Credit packs** | Your offers: name, credits, **Price** in your currency, **Enabled**. Plus the **Margin calculator**: what a credit costs you, what you sell it for, and your profit per month. |
| **Coupons** | Discount codes for credit packs, renewals and the shop. |
| **Payment setup** | Your own 11Pay store (chapter [Shop & payments](./shop-and-payments.md)), your **Currency**, what can be paid, and **Manual payments** (**Offer manual payment**, **Payment details for the buyer**). |

If it says "Your accounts cannot buy credits from you yet" at the top, one of
these is missing: connect your 11Pay store or allow manual payment, enable
credit sales under **What can be paid** (**Resellers buy credits**) and create
credit packs.

Your buyers' orders are under **Orders** in the menu. For bank transfers:
**Payment received** books the credits, **Cancel order** cancels.

Accounts without the permission **Create sub-resellers** see **Sales &
payment** instead: the same payment setup, but only for their storefronts
(coupons, 11Pay, manual payments), without credit packs.

---

## 7. Storefronts (BETA)

Under **Storefronts** you run your own shops with your own brand on your own
domains, where customers buy lines directly. You can create as many as you
like with **New storefront**.

When your storefront sells a line, your price for it comes from your balance,
so keep enough credits. A storefront only sells the packages you may sell, for
the periods you pick on its **Offer** tab (1–12 months, 2 years), each at your
own price or the automatic one, never below the operator's minimum; a longer
period costs you the package's credits scaled to it (3 months of a 1-month
package: three times its credits). With an unlimited plan (section 10) sales,
renewals and free trials cost you no credits.

How a storefront is built is explained in the chapter
[Shop, payments & newsletter](./shop-and-payments.md).

---

## 8. Overview and support

### Reseller Reports

Credits and lines for you and all accounts below you in a period (**From** /
**To**): **Credits received**, **Credits used**, **To sub-resellers**, **Lines
created**, **Extended**, **Active lines** and the balance, plus the chart
**Last 12 months** and **CSV** to download.

### Live Connections

Which of your customers is watching what right now. **Disconnect** ends a
connection.

### Tickets

Tickets always go one account up: customers write to the owner of their line,
every reseller to the account directly above it, top-level resellers to the
operator's team.

- **Inbox**: requests from your customers and what accounts below you escalate.
- **My requests**: what you sent up yourself. **New ticket** goes to the account
  above you.
- **My tree**: tickets in all accounts below you, to follow along.
- In a ticket, **Escalate to {name}** passes it up. You stay responsible for it,
  and the answer comes back to you. The customer does not see the escalation.
- Plus **Saved replies**, **Rules** and **Statistics** for your own inbox; you
  can read the operator's **Status page** and **Knowledge base**.

More in the chapter [Tickets & problem reports](./tickets-and-reports.md).

### Requests and problem reports

- **Requests**: with **New request** you ask for movies and series for your
  customers. Only the team can approve or decline them.
- **Problem Reports**: **Report problem** if a channel, movie or series does not
  work properly. The report goes straight to the operator's team.

---

## 9. My Account

Besides password, 2FA, passkeys, sessions, API keys and webhooks (as for every
account), resellers have their own sections here:

- **Business**: **Company** and the **DNS** your customers connect to, e.g.
  `http://tv.example.com`. Empty = the server URL. Without the permission
  **Own brand and DNS** it says: "Your lines use the domain of the account above
  you."
- **Your domain** (with the permission **Own brand and DNS**): where your
  domain must point, and whether it does (section 9.1).
- **Branding (white label)**: **Brand name**, **Logo**, **Colour** and **Support
  contact** that your customers see. Without the permission: "The brand comes
  from {name}."
- **Credits** with your credit history.
- **Unlimited plan** (section 10).
- **Access text**: what **Copy access** in a line's **Access** dialog gives you to
  pass on to the customer, one **Text** per **Language** of the line, with
  placeholders such as `{server}`, `{username}`, `{password}`, `{m3u}` and
  `{expiry}`. The **Preview** fills it in for a line that does not exist.
  Without a text of your own the panel's text is used (**Use the panel's
  text**). Without the permission **See line passwords** the dialog shows no
  access text.

### 9.1 Your domain: a CNAME to the main server

Your domain points **only to the main server**, never to a stream server. The
main server answers everything your customers use under your name: the player
API, playlists and the EPG (their links start with your domain), the set-top
box portal, the customer area with your brand and the streams; it sends the
streams on to the stream servers itself. You never need a stream server's
address.

1. Enter your domain under **Business › DNS**, e.g. `http://tv.example.com`, and
   **Save**. Leave out a port: the main server answers on ports 80 and 443 only.
2. Under **Your domain**, copy the **CNAME target** (with **Copy**).
3. At your DNS provider, create a CNAME record for `tv.example.com` that points
   to this name. Turn off any proxy there (DNS only). If the main server has no
   domain name yet, the card shows an **A record** with its address instead.
4. Wait a few minutes. The card checks the record by itself:

| Message | Meaning |
|---|---|
| "Points to the main server: CNAME to {name}." | Done. |
| "Points to the main server: A record to {ips}." | Works. A CNAME record is better: it follows the main server when its address changes. |
| "Does not point to the main server: …" | The record leads somewhere else; correct it. |
| "No DNS record found yet. …" | The record is missing or not visible yet. |
| "The main server answers on ports 80 and 443 only. …" | Remove the port from your DNS. |

HTTP works at once, also for old set-top boxes. HTTPS starts by itself: the
main server gets a certificate for your domain on its first visit.

---

## 10. Unlimited plan

Instead of credits per line you can have an **unlimited plan**: a monthly fee in
credits, and in return lines of any duration without credits per line, up to a
fixed number of active lines (yours and those of all accounts below you). Plans
are only for top-level resellers; you pick one under **My Account › Unlimited
plan** with **Choose plan**, or the operator puts you on one.

Important:

- The fee is booked from your balance on the due date. Buy credits in time.
- If the balance is not enough, the plan is overdue. After the grace period all
  lines stop, yours and those of the accounts below you, until it is paid.
- While the plan is not paid, your storefront sells and renews nothing. When the
  active lines are used up, it sells no new lines. Buyers read "This is not
  available right now." An order already placed is delivered as ordered.
- An expired line you extend and a disabled line you switch on count towards the
  active lines like a new one.
- You cannot switch back to credits yourself; only the operator can.

With a plan the line form shows the cost as "free (unlimited plan)", and you
choose the **Expiry date** yourself.

---

## 11. Frequently asked questions

**I see no package when I create a line.**
The operator creates the packages; you see the ones your permission
**Packages** allows. Ask the account above you.

**Why does a line cost me more or less than the package says?**
The account above you sets your price per package (**Permissions & Prices**).
The line form shows what you pay.

**"Not enough credits."**
Your balance does not cover the package. Buy credits (**Buy Credits**) or ask the
account above you.

**I paid, but the credits are not there.**
For a bank transfer your provider has to confirm the payment first. You see the
status under **Buy Credits › My orders**.

**My sub-reseller should use its own domain.**
On its **Permissions & Prices** page set **Own brand and DNS** to **Own value**
**Yes** (you need the permission yourself). It then enters the DNS itself under
**My Account** and points it with a CNAME record to the main server (section
9.1).

**Can I create a sub-reseller in another group?**
Only in the groups of your permission **Groups of its sub-resellers**. Ask the
account above you or the operator for more.

**Can I take credits back from a sub-reseller?**
Yes, up to its current balance: **Actions › Transfer credits › Take back**
(section above). Credits it has already spent on lines stay spent.

**Why are my lines stopped although I have credits?**
Then an unlimited plan is probably not paid, yours or the one of an account
above you. The dashboard shows a note.
