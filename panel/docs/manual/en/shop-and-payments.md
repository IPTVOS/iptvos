---
description: "Set up 11Pay or manual payments in IPTV OS, build and publish a storefront, and look after orders, customers and newsletters."
---

# Shop, payments and newsletter

In the **shop** customers buy lines from you directly: they pick a package, pay
and get their access at once. Resellers buy credit packs there. This chapter
shows how to set up payments, build and publish a storefront, and then look
after orders, customers and newsletters. The running example: the storefront
"Kanalstern" on `shop.kanalstern.example`, which sells the package
"Germany · 1 month" for €9.99.

In the menu you find everything under **Customers & sales › Shop** and
**Customers & sales › Customers**.

The shop and crypto payments are also described on iptv-os.com: [Shop and crypto payments](https://iptv-os.com/features/shop-payments).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Storefront** | A sales website with its own name, theme, texts, languages, currency and domains. You can have as many as you like. |
| **Main shop** | The shop older panels had before storefronts existed. It answers on the panel's address and cannot be deleted. New panels have none. |
| **Draft** / **Published** / **Closed** | The three states of a storefront. Only a published one is open to visitors. |
| **Payment setup** | 11Pay or manual payment. It applies to all your storefronts. |
| **Order** | A purchase in the shop: a new line, a renewal or a credit pack. |
| **Customer account** | The account a customer signs in with in the **Customer area**. It holds their lines and orders. |

In short:

> **Set up payment first, then build the storefront, then publish it.**

---

## 2. Where things are

**Customers & sales › Shop** has three tabs: **Storefronts**, **Shop
statistics** and **Newsletter**. The orders have a menu entry of their own,
**Customers & sales › Orders** (section 8). The **Storefronts** page has tabs
of its own:

| Tab | Content |
|---|---|
| **Storefronts** | Your storefronts and your resellers' storefronts. |
| **Payments** | 11Pay, manual payments, what can be paid, currencies. A red dot shows that something is still missing. |
| **Shop categories** | The storefronts' top navigation and the channel logos. |
| **Credit packs** | Amounts of credits resellers can buy. |
| **Unlimited plans** | Monthly plans for resellers. |
| **Coupons** | Discount codes. |
| **Rewards** | Invite a friend and loyalty credit. |
| **E-mail protection** | No free trial for throwaway addresses. |

Which packages a storefront sells you set in the package itself (chapter
[Packages](./packages.md), section "Sale to customers").

---

## 3. The example: the storefront "Kanalstern"

### Step 1 – Set up payments

**Shop › Storefronts**, tab **Payments**. If it says "Payments are not set up
yet" at the top, nobody can pay yet. You can offer more than one method.

**11Pay** starts off. Each reseller connects their own store.

1. Set up a receiving wallet in 11Pay. Then open **Developers** and select **Create panel key**. The card **Connect your IPTV OS panel** also shows the API address.
2. Under **11Pay API address**, enter the public HTTPS origin of your 11Pay API. Enter the `ipk_` key in **API key**. Never enter a wallet key or recovery phrase.
3. Select **Verify and connect**. Check the displayed store name and ID. This does not turn on checkout.
4. Use a three-letter currency and select **Enable 11Pay**. If a storefront limits payment methods, include **11Pay** there too.
5. **Test connection** checks the store and any registered webhook. With a public HTTPS panel URL, a signed notification prompts an invoice check. The panel also polls for updates.

**Turn off** stops new 11Pay orders. Use **Change connection** while disabled to switch stores. Keep the previous store and its key available until pending orders have settled. Manual orders keep their method.

In **Buy Credits**, each pack shows **Pay with 11Pay** when that method is selected. If sales close, existing orders remain in **My orders**. Check the order status there before starting another payment.

Money that arrives after the deadline, is too little when the invoice closes or cannot be matched never delivers an order. The order closes, you get a notice, and you settle it with the buyer in 11Pay.

**Moving from BTCPay**

BTCPay Server is no longer part of the panel since version 2.0.2. The update deletes the stored connections and their keys. A storefront that took BTCPay takes **11Pay** instead; connect it so customers can pay with crypto there again. Paid orders stay in the list.

The panel no longer checks open BTCPay orders itself. They are marked **BTCPay (removed)**. Look in BTCPay whether the money arrived, then choose **Payment received** or **Cancel order** in the order's menu. Afterwards you can delete the panel's webhook and API key in BTCPay.

**Manual payments** (bank transfer, PayPal, cash):

1. **Offer manual payment**: on.
2. **Payment details for the buyer**: e.g. IBAN and recipient. The buyer sees
   them next to the order reference.
3. The panel reports new manual orders through the notifications. You confirm
   them once the money has arrived (section 8). An order nobody pays closes
   after 7 days.

Under **What can be paid** you switch on what people pay for:

| Switch | Effect |
|---|---|
| **Resellers buy credits** | Your direct resellers buy credit packs. Sub-resellers get their credits from their reseller. |
| **Customers renew their line** | Customers of your own lines renew in the customer area. |
| **Shop for new customers** | New customers choose a package, pay and get their line at once. |
| **Customers create accounts** | New customers sign up with e-mail and password. |

For "Kanalstern": **Shop for new customers**, **Customers renew their line**
and **Customers create accounts** on. As soon as something on the tab is
changed, the bar at the bottom of the window shows "Unsaved changes" with
**Discard** and **Save n changes**; one click saves every card of the tab,
the currencies too.

> **Caution:** Without **Shop for new customers** the checkout of your
> storefronts is closed to new customers, even when a storefront is published.
> The check before publishing does not look at this switch.

More cards on the same tab:

- **Renewal reminders**: an e-mail to your customers 1–30 days before expiry,
  with a link to renew. Needs the e-mail setup. **And again** adds further
  e-mails 7, 3 or 1 day before; each goes out once, and a line that is already
  closer to its end gets only the latest one. **Test lines** sets from which
  length on tests get it too (default: **From 24 hours**), or **All test
  lines** or **No e-mail**. A test is reminded once half of its time is over.
- **Restream packages**: **Sell restream packages**. The packages and their
  discount per period are under **Packages › Restream packages**; which ones a
  storefront sells, for which periods and at what price, on its **Offer** tab
  (step 4).
- **Currencies**: the currency of your prices, the further ones your
  storefronts can sell in, and the **Rounding of converted prices**, e.g.
  **To .99** (12.37 → 11.99).
  - **Main currency**: you type every price in it, `EUR` at first. When you
    change it, the panel does **not** convert amounts: 9.99 EUR becomes
    9.99 USD, also for credit packs and reward balances. Check your prices
    afterwards. Orders already placed keep their currency. Manual rates are
    recounted to the new main currency; if it had no rate, type them again.
    Your own storefronts that sell in the old main currency move along, with
    their own prices and the minimum prices for resellers. A package with an
    exact price in the new currency takes that price.
  - **Automatic**: the panel reads the rate itself from
    [Frankfurter](https://frankfurter.dev) and uses it with your **Markup**
    (e.g. `2` %). The card shows the market rate and its date. This is how the
    currencies are set on a new panel.
  - **Manual**: you type the rate (1 EUR = …). It stays as you typed it.
  - **Not offered**: no storefront can sell in this currency.
  - **Update automatic rates**: **Every 12 hours** or **Every 24 hours**.
    **Fetch rates now** reads them at once, at most once a minute.

> **Privacy:** While a currency is set to **Automatic**, the panel asks
> `api.frankfurter.dev`. The request carries none of your data, but the
> service sees your server's IP address. Manual rates contact nobody.

Two safeguards keep a price list with automatic rates from jumping:

- A failed fetch keeps the last rate. The card says "The last fetch of
  exchange rates failed", the panel sends a notification and tries again a few
  hours later.
- A rate that moved more than **Hold a move above** (default 5 %) since the
  last one is held. **Use new rate** takes it.

An exact price per currency on a package (**Packages › edit › Other
currencies**) never moves, whatever the rate.

### Step 2 – Packages and categories

1. Open the package "Germany · 1 month" and switch on **Offer in the shop and
   for renewals**, **Price (EUR)** `9.99` (chapter [Packages](./packages.md)).
2. Optional: **Shop › Storefronts**, tab **Shop categories**, **New
   category**, e.g. "Germany" with **Address** `germany`. Categories make up
   the top navigation of the shop. Without a category every package is listed
   under "Plans". You assign the package in its form under **Presentation in
   the shop › Shop category**.

Under **Channel logos in the shop** you pick up to 40 channels for the logo
band below the hero. Without a choice the shop takes different channels with
an https logo every day.

### Step 3 – Create the storefront

**Shop › Storefronts**, **New storefront**. "Three steps to a draft."

1. **Theme**: e.g. "Light and airy, rounded cards, a soft gradient."
   **Continue**.
2. **Identity**:
   - **Name**: `Kanalstern`. Every storefront of the panel needs its own name
     (**Suggest another name** shuffles one).
   - **Main colour**, **Currency**, **Default language** and **Languages**.
   - Optionally **Who is this shop for?** with **Country**, **Focus** and
     **Tone of voice**.
   - **Create draft**.
3. **Domain**: bind a free domain of the panel or add a new host (step 5). Or
   **Open the editor** and do it later.

The new storefront is a draft with sample pages. The sample texts are marked;
you rewrite them before publishing.

### Step 4 – Design it in the editor

The editor saves by itself ("All changes saved"), has **Undo** / **Redo** and
a preview on the right. Click a section in the preview to edit it. The tabs:

| Tab | What you set there |
|---|---|
| **Brand** | Name, logo, browser icon, image for shared links, theme, colours, type and shape. **Offer as a template to resellers** makes the storefront a template for reseller storefronts. |
| **Pages** | The pages in menu order (home, pricing, FAQ, devices, channels, contact, own pages) and their sections. Texts marked "Rewrite before publishing" must be replaced or kept. |
| **Offer** | Which packages the storefront sells (**Sell everything that is in the shop** or one by one) and for which **Periods and prices**, its restream packages, **Price adjustment**, **Free trials**, categories and **Payment methods**. |
| **Languages & SEO** | Languages, currency, **Site title** and **Site description**. Every storefront needs its own. |
| **Legal & support** | **Terms of service (link)**, **Privacy policy (link)**, imprint, refund line, support contacts, **Order by message** (WhatsApp/Telegram), **Sell through another shop** (e.g. WHMCS, section 4). |
| **Options** | Sections and checkout: coupon field, devices on sale, **Announcement bar**, **Free trial card**, reviews, **Abandoned checkouts**. Some options depend on the plan. |
| **Domains** | The storefront's addresses (step 5). |
| **Posts** | Blog, news, offers and help texts. |
| **Reviews** | What buyers wrote: publish, hide, reply. Only buyers write reviews, after a paid order. |
| **Statistics** | Visitors, orders, sales per currency and hero tests (A/B). |
| **Health** | "What this storefront needs to sell." With **Fix all safe items**. |

About the **Price adjustment** on the **Offer** tab: it raises or lowers every
price of the storefront against the package's price, e.g. −10 = ten percent
cheaper. The panel only saves values from −50 to 100.

#### Periods and prices

Each storefront decides for which periods it sells each package: 1 to 12
months and 2 years. **Periods** in a package's row opens them:

- Tick the periods sold here. Without a choice a line package is sold for its
  own term (a 30-day package: 1 month) and a restream package for 1–6 months.
  **Back to the default periods** removes the choice.
- Leave the price empty for the **automatic** one: the package's price for
  its own term in this storefront, scaled to the period and rounded like every
  price. "Germany · 1 month" at 9.99: 3 months 29.99, 12 months 119.99. A
  restream package's automatic price is its monthly price less its
  **Discount per period** (chapter [Packages](./packages.md)).
- Or type a price of the storefront's own (**own price**), e.g. 12 months
  `89.00`. The tile shows what that is per month.

The row shows the periods sold with their prices ("1 month €9.99 · 12 months
€89.00"). The pricing page and the shop show one plan per period; with the
pricing section's term tabs a visitor switches between the periods. The
period bought sets the line's expiry: 12 months = twelve calendar months from
the payment (a renewal: from the current expiry). The price of extra
connections and, in a reseller's storefront, the credits are scaled to the
period the same way.

**Renewal with a bigger package:** the customer pays the period plus the
difference between the two packages for the time the line still has. The renewal
shows both amounts and the total before the customer pays. A smaller package
applies as soon as the payment arrives, and nothing is refunded. Restream
packages work the same way. A package without a price in the shop counts by its
connections: only a package with more connections costs a difference. In a reseller's
storefront the reseller still pays the full difference in credits. Lines that are
switched off and lines that never expire are not offered a renewal.

For "Kanalstern": open **Periods** for "Germany · 1 month", tick 3 and 12
months and give 12 months the price `89.00`.

In a reseller's storefront each period also shows the **minimum** (the
operator's lowest price for the package, times the period) and what a line of
that period costs the reseller in credits. A price below the minimum is not
taken.

#### Free trial

The **Free trials** card holds the storefront's free trial: its **Trial
packages** (empty = no trial here) and **One trial per IP address within**
1–365 days (default 30). Always: one trial per customer account, only with a
confirmed e-mail address, none for throwaway addresses (section 7).

> **Tip:** If there are no pages at all yet, **Fill with demo content** fills
> the storefront with its theme's standard pages. What you wrote yourself
> stays.

### Step 5 – The domain

On the **Domains** tab under **Add an address**:

- **A free domain of the panel**: an already verified domain that belongs to
  no storefront. Choose it and **Bind**.
- **A new host**, e.g. `shop.kanalstern.example` without `https://`, then
  **Add host**.

For a new host, point an A record at your panel's server. The certificate is
created by itself on the first visit (**Certificate OK**). A storefront has up
to 5 domains. The first is the **Main address**; the others redirect to it.

### Step 6 – Publish

1. Click **Publish**. The window **Ready to publish?** runs every check at
   once. "What is red stops publishing; warnings may stay."
2. Red are, for example:
   - "No domain is bound to the storefront"
   - "Terms and privacy links are missing"
   - "No package can be sold here" (no package with a price in the
     storefront's currency)
   - "No payment method is set up"
   - "Sample or copied texts are still in the pages"
   - "It is too close to another storefront"
3. **Go to {tab}** jumps to the right place. When nothing is red any more,
   **Publish**. "The storefront is live."

The **Distinctness** check compares the storefront with your other
storefronts: texts, titles, name, logo, colour and layout. Several sites that
sell the same thing with the same words can lose their search ranking. The
check does not compare with sites elsewhere on the web.

**Unpublish** makes the storefront a draft again; its addresses then show "not
available". **Copy preview link** gives you a link that works for one hour,
even without a domain.

---

## 4. Managing storefronts

A storefront's card shows the status, the domain and the figures of the **Last
30 days** (visitors, orders, revenue). In the card's menu:

| Action | Effect |
|---|---|
| **Duplicate** | A draft with the same pages and settings and a new name. Every text is marked for rewriting. Logo, images and SEO texts are not copied. |
| **Reset shop** | Builds the storefront again with a theme you pick: pages, posts, colours, logo, images. Name, domains, packages, prices, payments and orders stay. You type the name to confirm. |
| **Close storefront** | The addresses show "this shop is closed", the checkout stops. Customers, lines and orders stay. The storefront is kept for 30 days. |
| **Delete storefront** | At once and for good, with pages, images, posts and reviews. Orders and customers stay. |

Closed storefronts are listed under **Closed storefronts**. **Restore** brings
one back as a draft. After 30 days the panel deletes it by itself.

The main shop cannot be closed or deleted, only reset.

### Resellers' storefronts

Under **Resellers' storefronts** you see your resellers' storefronts. You can
close, restore, reset or delete them; only their owner edits them. Resellers create
as many storefronts as they like. How resellers run their storefronts is
explained in the chapter [The reseller panel](./reseller-panel.md).

At the top of **Resellers' storefronts** you find the switch **Resellers may sell through
another shop**: "Reseller storefronts may send buyers to their own shop (e.g.
WHMCS). When this is off, their plans use the checkout again." It is on by
default; your own storefronts always may.

### Sell through another shop (e.g. WHMCS)

If you bill in WHMCS or another shop, a storefront can send buyers to that
shop's cart instead of the checkout. The other shop then bills every line of
this storefront and creates it through the API; the panel takes no money there.
How WHMCS does that is explained in the chapter
[API & WHMCS](./api-and-whmcs.md#who-takes-the-money-panel-or-whmcs).

In the editor, tab **Legal & support**, card **Sell through another shop**:
"Send buyers to the cart of your billing system (e.g. WHMCS) instead of the
checkout."

1. Switch on **External shop (e.g. WHMCS)**: "Plans link to the other shop. It
   bills every line of this storefront and creates it through the API: the
   panel takes no payments here – no renewals, plan changes, extra connections
   or restream."
2. **Order address for every plan**: "Used for each plan without an address of
   its own. Leave it empty to set one per plan." For example
   `https://billing.example.com/cart.php?a=add&pid=12&billingcycle=monthly`.
3. Under **Address per plan**, give a plan its own address, e.g. the cart link
   of the matching WHMCS product with its billing cycle. Next to each plan it
   says where it is ordered: **Its own address**, **The address for every
   plan** or **Not shown**. A plan without either address is not shown in the
   storefront.
4. **Renew address** (required): "Your shop's client area. Customers renew and
   manage their lines there; the Renew button in the customer account links
   there. Required." For example
   `https://billing.example.com/clientarea.php?action=services`.
5. **Customers may sign in to the panel (read-only)** (on at first). On:
   "Customers see their lines, access data and devices here, change their
   password and open tickets. Every payment links to your shop." Off:
   "Customers sign in only in your shop: the panel's sign-in links to your
   client area and open sessions end. The panel's free trials then cannot be
   requested here either."
6. **Keep free trials on the panel** (on at first): "The free trial works as
   before: it is requested here and the line is created at once." Off: "The
   trial button links to the trial package's address in your shop. Without one,
   no trial is offered." The trial packages then get an address field each.
   With the sign-in switched off (step 5), this box goes off and cannot be
   ticked: a trial on the panel needs a customer account here.

Rules:

- Only full addresses that start with `https://` are accepted: "Enter a full
  address that starts with https://". Below each field the editor shows where
  the link goes ("Opens {host}").
- "The campaign and referral tags of the visit (utm_source, utm_medium,
  utm_campaign, utm_term, utm_content, ref, aff) are added to these links." So
  your statistics in the other shop still know where the buyer came from.
- Without either address the storefront cannot be saved: "Enter the address for
  every plan or at least one per plan. Otherwise the storefront cannot be
  saved."
- Without the **Renew address** it cannot be saved either: "Enter the address of
  your shop's client area. Otherwise the storefront cannot be saved."
- With the external shop on, **Order by message** is off: "Plans are ordered in
  your external shop (see below), so ordering by message is off."
- There is no mixed mode: the storefront's checkout sells nothing, and the
  panel takes no renewals, plan changes, extra connections, restream orders or
  coupons for its lines. Only the free trials can stay on the panel.
- If you switch an existing storefront over and it still has unpaid orders from
  the checkout, the editor says so: "{n} open orders of this storefront were
  placed in the panel's checkout. They stay open – nothing is cancelled –, but
  customers are no longer shown how to pay them." Customers see "No longer paid
  here" next to such an order instead of **Pay now**.
- If you switch **Resellers may sell through another shop** off, reseller
  storefronts see: "The operator has switched this off for reseller
  storefronts. Your plans use the checkout again until it is switched back on."

---

## 5. Coupons

**Shop › Storefronts**, tab **Coupons**, **New coupon**:

| Field | Effect |
|---|---|
| **Code** | 3–40 letters, digits, - or _, e.g. `WINTER10`. Not case-sensitive. |
| **Discount** | **Percent** (1–100) or **Fixed amount**. A fixed amount has a currency and works in storefronts that sell in it. |
| **Value** | e.g. `10` for 10 %. |
| **Valid for** | **Everything**, **Credit packs (resellers)**, **Renewals** or **Shop (new lines)**. |
| **Max. uses** | 0 = unlimited. |
| **Valid until** | Empty = no end. |
| **Once per buyer** | On by default: one use per customer or reseller, for one paid order. |

A coupon works in all your storefronts. The discount is at most the order's
amount; if the order becomes free, it is delivered at once. You can hide the
coupon field in the checkout per storefront under **Options**; coupon links
keep working.

---

## 6. Credit packs and unlimited plans

**Credit packs** are the offers resellers buy credits from you with: **New
pack**, **Name**, **Credits** (e.g. 100), **Price** in your base currency,
**Enabled**. The table also shows the price **Per credit**. For resellers to
buy, **Resellers buy credits** must be on (step 1). Paid credits land on the
reseller's account at once.

**Unlimited plans** are a monthly fee in credits instead of credits per line.
**New plan**:

| Field | Effect |
|---|---|
| **Active lines** | The limit for the whole tree: own lines and those of all sub-accounts. Default 500. |
| **Credits per month** | Booked from the account's balance every month. Default 100. |
| **Sub-accounts included** / **Credits per extra sub-account** | Every sub-account above the included ones costs extra each month. |
| **Description (shown to resellers)** | What the reseller sees when choosing. |
| **Enabled** | Resellers dealing with you directly can choose the plan. |

Below, **Accounts on a plan** shows status (**Paid**, **Overdue**,
**Suspended**), usage and the next payment. A plan that accounts use can only
be deleted once they are switched over. How an account gets a plan and what
happens when it is overdue is in the chapter
[Resellers & credits](./resellers-and-credits.md), section 6.

---

## 7. Rewards and e-mail protection

**Rewards** (tab **Rewards**) give customers credit
for their next orders:

- **Invite a friend**: a customer shares a link. When the friend's first order
  is paid, **The inviter gets** and **The friend gets** their credit. Plus
  **Minimum first order** and **Cap per inviter**.
- **Loyalty and spending**: **Loyalty share** (0–50 % of every paid order
  back), **Share of a friend's later orders**, **Balance expires after
  (days)** and **Balance may pay up to** (share of an order).

Rewards are only given after payment, never for free or trial orders. Balances
are kept in the main currency: an order in another currency is converted with
the rate under **Payments**; without a rate it earns no reward. You
adjust a single customer's balance in **Customers** (section 10).

**E-mail protection** applies to the shop's free trial. With **Refuse throwaway
addresses** nobody with a 10-minute mail gets a trial. The panel checks
against lists it updates daily (**Lists**, **Update now**) and against your
**Own rules** (**Block** / **Allow**; allow wins over every list). **Check an
address** shows in advance what would happen to an address. The panel never
takes big providers such as Gmail or Outlook from a list.

---

## 8. Orders

**Customers & sales › Orders** lists your orders with their payment status:
shop, renewals and credit purchases. The number beside the menu entry counts
the orders still waiting: manual payments you have to confirm and payments in
progress (11Pay). Resellers see the same number for their own sales. The page has two tabs,
**Orders & invoices** and **Credit ledger** (owner only); old links to
`/billing` lead here. Filters: **All**, **Paid**, **Waiting for payment**,
**Failed**. Each row shows the kind (**New line**, **Renewal**, **Credits**),
the buyer, the price, a coupon used, and the payment
method.

| Status | Meaning |
|---|---|
| **Waiting for payment** | Not paid yet. Manual orders stay like this until you confirm or cancel them, the customer cancels, or 7 days have passed. |
| **Paid – waiting for confirmation** | 11Pay has seen the payment, but it is not confirmed yet. |
| **Paid** | Delivered. |
| **Only {v} paid – not delivered** | Too little paid. Nothing was delivered. |
| **Paid {v} – more than ordered** | Delivered as ordered; the panel reports the overpayment. |
| **Expired** | The 11Pay invoice expired, or 11Pay reported no payment within 30 days. |
| **Failed** | Delivery went wrong; the reason is under the description. |
| **Closed** | A manual order that was cancelled or not paid within 7 days. |
| **Invalid** | An online payment that ended without a valid payment. |

The panel delivers a paid order by itself:

- **New line**: the panel creates the line with a random username and
  password, attaches it to the customer account and e-mails the access.
- **Renewal**: the time is added to the line, with the chosen package.
- **Credits**: the credits go to the reseller's account.

### Example: confirm a bank transfer

1. Filter **Waiting for payment**. The row is marked **Manual / bank
   transfer**.
2. Compare the amount and the reference with your bank statement.
3. In the row's menu, **Payment received**. "Only when {amount} (reference
   {ref}) arrived: the order is delivered at once."
4. Confirm. "Payment confirmed – order delivered".

If no money came, **Cancel order** closes the order without delivery; it then
shows **Closed**. The customer can cancel an own unpaid manual order in the
customer area too, and after 7 days the panel closes it. A coupon and reward
balance used for it are free again. If the money comes later all the same, choose
**Payment received** on the closed order: it is delivered as usual. 11Pay orders have **Open invoice** and **Check payment
now**.

### A paid order that failed

If a paid order could not be delivered (for example because its package was
deleted), it shows **Failed** with the reason. Solve the reason and choose
**Deliver now** in the row's menu. An order is delivered once, however often you
click. For 11Pay orders the panel checks the payment again first. If the line of a
renewal was deleted, there is nothing to deliver: return the money by hand and
close a manual order with **Cancel order**.

A yellow line under a delivered order tells you what to look at, for example that
the line is switched off or that the customer had already used a first-order
package, or that the customer paid too much: if two renewals with a bigger package
were open and both are paid, the second one names the difference that was paid
twice. A reseller is charged its credits for the difference only once; if the line
got more time while the order waited, the difference for that time is charged too. The panel
delivers such orders, because the customer has paid, and
reports them through the notifications.

**Older orders** at the end of the list loads the next 100.

The panel has no refund. Return money by hand, and deactivate or
delete the line yourself.

### Credit ledger (owner only)

The **Credit ledger** tab shows every credit booking of the panel with
**Credits issued**, **Spent on lines**, **Refunded** and **On accounts now**. The
money received for credits is added up per currency.
"Every booking is chained by hash and cannot be changed or deleted." The panel
checks the ledger daily; **Check now** runs the check at once. You fix a
mistake with a correction on the reseller (chapter
[Resellers & credits](./resellers-and-credits.md)).

---

## 9. Shop statistics

**Shop › Shop statistics**: "Who visits your shop and your storefronts, what
they look at, where they come from and what they buy. Measured here, first
party: no cookies, no consent banner."

At the top of the page:

- The storefront: **All storefronts** or one of them. The orders and the
  revenue shown are those of the same storefronts.
- **{n} live visitors**: the visits with a sign of life in the last five
  minutes.
- The period: **Today**, **Yesterday**, **Last 7 days**, **Last 30 days**,
  **Last 90 days**, **Last 12 months**, **This month**, **Last month**,
  **This year**, **All time** or **Custom…** with two dates. Days are cut in
  the panel's time zone.
- **Export CSV** saves the chart's numbers of the period as a file.

Below it:

- Five figures, each with its change against the period before: **Visitors**,
  **Sessions**, **Page views**, **Bounce rate** and **Session duration**. The
  small "i" beside a figure says how it is counted. A month, a year or a day
  that is still running is compared with the same span of the one before
  (1–3 December with 1–3 November, up to the same time of day), a finished one
  with the whole period before, the "Last … days" periods with the days right
  before. Hover over the change to see the days it is compared with.
- **Over time**: one chart with two series you pick from the five figures.
- Cards with tabs. Each lists the ten strongest rows; **Details** opens the
  full list, which can be exported too.
  - **Location**: **Country**, **Language**
  - **Pages**: **Page**, **Entry pages**, **Exit pages**, **Not found**
  - **Sources**: **Referrer**, **Campaign**, **Source**, **Medium**, **Keyword**
  - **Devices**: **Device**, **Browser**, **OS**
  - **Events and conversions**: **Conversions** (paid orders and revenue per
    currency), **Events** (a package chosen, the checkout started …) and
    **Packages**

Click a row to filter the whole report by it, for example by a country or by
an entry page. The filter appears as a chip under the head row; a click on the
chip removes it. Paid orders and revenue are not narrowed by a filter.

How the figures are counted:

- A **visitor** is counted once per day and storefront. Over several days the
  daily visitors are added up: a person who comes on three days counts three
  times. Nobody is followed from one day to the next and no address is stored.
- A **session** is a visit: the pages and actions of one visitor with no pause
  longer than 30 minutes.
- **Bounce rate**: the share of sessions with exactly one page view and no
  other action. **Session duration** is the time between the first and the
  last sign of a session.
- Sessions exist from the version that introduced them. For older days the
  page shows visitors and page views only and says from which day sessions are
  counted.
- Visits from data-centre networks are counted apart: the networks of hosting
  and cloud providers, which is where automated visits come from, and also
  where most VPN services end. The page says how many sessions it leaves out;
  **Show them** includes them.

The report also has countries and languages, devices, browsers and systems,
campaigns, the whole history, filters by them and the comparison with the
period before.

**Revenue** counts every paid order of the period for the chosen storefronts,
resellers' credit purchases included, per currency. The editor's
**Statistics** tab shows the same report for a single storefront, followed by
its way from visitor to paid order and its sales for the same period, and its
hero tests since they began.

---

## 10. Customers

**Customers & sales › Customers** lists the customer accounts of the customer
area: name, lines, **Paid**, **Customer since**, **Last sign-in**. **Search…**
looks in the e-mail, the name and the notes of all customers, and a click on a
column header sorts all of them. Customers usually create their account themselves in the shop or the customer area.
With **New customer** you create one yourself: e-mail, name, language and
either **Send invitation** (a link to set the password, valid 72 hours) or
**Set password**.

A click on a customer opens their overview:

| Part | Content |
|---|---|
| **Account active** | Off: the customer cannot sign in; their lines keep working. |
| **E-mail confirmed** | Without a confirmed e-mail there is no free trial and no newsletter. The customer can still buy. |
| **Lines** | Their lines. **Add line** attaches a line by username, **Take out of the account** detaches it. |
| **Rewards** | Balance and history, **Adjust balance**. |
| **Orders & invoices** | Their orders with status. |
| **Notes** | "Only visible in the panel." Saved when you leave the field or close the window. |

Plus **New password for the customer** and **View as customer**: this opens
the customer area as the customer sees it, for one hour and view only.
**Delete** only removes the account; the lines stay and keep working.

---

## 11. Newsletter

**Shop › Newsletter**: "News and offers by e-mail to your customers who agreed
to it." E-mail must first be set up under **Settings › E-mail**.

Who gets it: only your own customers who agreed at sign-up or in their account
and confirmed their e-mail address. Lists from elsewhere cannot be used. Every
e-mail has an unsubscribe link that counts at once. Only the customer can give
consent.

### Example: announce new channels

1. **New newsletter**, template **New channels** (or **Blank**).
2. **Subject**, **Preview line** and text, in the **Editor** or as **Plain
   text**. Placeholders such as "Customer's name" or "Shop link" are filled in
   per recipient. **Preview (example values)** shows the result.
3. On the right, the **Audience**:
   - **Everyone who agreed**
   - **Customers with an active line**
   - **Lines expired (win back)**
   - **Tried, never bought**
   - **Signed up, no line yet**

   Optionally a language as well. The panel shows the number of recipients
   and how many it skips. If the number could not be read, **Try again** asks
   for it once more; until then the newsletter cannot be sent.
4. **Test to me** sends it to your own address.
5. **Send**, or pick a date and **Schedule** (up to 6 months ahead). **Save
   draft** keeps it.

Skipped are addresses that bounced or complained before, and customers who
have not opened a newsletter nor signed in for a long time. The most engaged
customers get it first.

### Sending

The panel sends through your own mail server, with no monthly limit, about 30
e-mails a minute.

A newsletter pauses by itself after five e-mail errors in a row, or when not one
of its first e-mails goes out. While it is sending you can **Pause** and
**Resume** it. A recipient whose e-mail failed is tried once more, after all
others: ten minutes later, or at once with **Resume**. Attempts made while the
mail server was down do not count. Two kinds are not tried again:

- **Address refused**: the mail server says that the address takes no mail.
  This does not pause the newsletter. Only when the first five are all refused
  and nobody has got it does it pause, because then it may be the setup of the
  mail server; **Resume** tries them again.
- **Unclear**: the e-mail went out, but the mail server's answer was lost,
  or the panel was cut off while sending. It may have arrived.

The report shows **Sent**, **Not sent**, **Opened**, **Clicked** and
**Unsubscribed**. **Not sent to** lists the newest 200 recipients who did not
(or not surely) get it, with the reason. **Use as a new one** copies it into a new
draft.

---

## 12. Who may do what?

| Part | Right (for staff) | Viewer |
|---|---|---|
| **Storefronts** | **Storefronts** or **Payments** | see, not change |
| Switch **Resellers may sell through another shop** (in **Resellers' storefronts**) | **Storefronts** or **Payments** on **Edit** | not shown |
| Tabs **Payments** to **Rewards**, **Shop statistics**; **Orders** | **Payments** | see, not change |
| **E-mail protection** | **Payments** and **Settings** | no access |
| **Credit ledger** | – | owner only |
| **Customers**, **Newsletter** | **Lines & packages** | see customers; no access to the newsletter |

Owners, admins and staff with write access may make changes. Only the owner
may use **Back to credits** on an unlimited plan. The team cannot edit
resellers' storefronts, only close, restore, reset and delete them.

---

## 13. Frequently asked questions

**My storefront is published, but visitors cannot order.**
Check under **Payments › What can be paid** that **Shop for new customers** is
on, and that the package has **Offer in the shop and for renewals** and a
price in the storefront's currency.

**A package does not appear in the shop.**
It needs **Enabled**, **Offer in the shop and for renewals** and a price. If
the **Offer** tab does not have **Sell everything that is in the shop** on, it
must be ticked there. Trial packages are never sold.

**Why can't I publish my second storefront?**
Usually it is too close to the first one, e.g. after **Duplicate**. Rewrite
the marked texts and change the theme, main colour or hero style.

**A customer paid by bank transfer but got nothing.**
Manual orders wait until you choose **Payment received** under **Customers &
sales › Orders**.

**Can I refund a paid order?**
Not in the panel. Refund the money by hand and deactivate the line
yourself.

**Can my customers order through WHMCS instead?**
Yes. Switch on **External shop (e.g. WHMCS)** on the **Legal & support** tab
(section 4) and connect WHMCS with an API key (chapter
[API & WHMCS](./api-and-whmcs.md)).

**What happens to the customers when I delete a storefront?**
Customers, lines and orders stay. Only the website with its pages, images,
posts and reviews is gone.
