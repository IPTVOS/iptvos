---
description: "Add team members with their own roles in IPTV OS, secure your account with 2FA and passkeys, use API keys and webhooks, read the audit log."
---

# Team, My Account and Audit Log

Under **Settings › Team** you decide who else works in the admin panel and what
they may do there. Under **My Account** every account looks after its own
profile, password, two-factor sign-in, passkeys, API keys and webhooks. The
**Audit Log** shows you afterwards who changed what.

The running example: you are the Owner of your panel. A new support person is to
extend lines and answer problem reports under the username `support1`, but must
not change anything on channels or settings. Your billing system also creates new
lines through an API key, and at the end you check the audit log to see what
`support1` did on their first day.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Team** | All accounts that work in the admin panel: Owner, Admin, Staff, Viewer. Resellers are not part of it. |
| **Role** | Sets roughly what a team account may do. |
| **Permissions** | For **Staff** only: **None**, **Read** or **Edit** per area. |
| **Invitation** | An e-mail with a link through which the person chooses their own password. |
| **2FA** | Two-factor authentication: after the password, a code from an authenticator app. |
| **Passkey** | Signing in with Touch ID, Face ID, Windows Hello, a phone or a security key. |
| **API key** | A key with which programs (e.g. WHMCS) use the panel on your behalf. |
| **Webhook** | The panel calls an address on your server when something happens, e.g. a line is extended. |
| **Audit log** | The record of every change and every sign-in. |

The short version:

> **Only the Owner creates team accounts. Give everyone their own account with
> as few permissions as needed, switch on 2FA or a passkey, and check the audit log
> when questions come up.**

---

## 2. The roles

| Role | What it may do |
|---|---|
| **Owner** | everything, including admin accounts. Only the Owner creates team accounts, changes roles and permissions, sees **Maintenance › Backups** and **Maintenance › Updates** and changes the access codes. |
| **Admin** | everything except the Owner's functions. Creates resellers, but no team accounts. |
| **Staff** | only the areas you open for them under **Permissions**. |
| **Viewer** | read-only access. Sees no passwords and no playlist links. The audit log and the logs stay closed to them. |

A panel always needs at least one active Owner. You cannot demote, disable or
delete the last Owner: "At least one active owner must remain."

> **Note:** The role descriptions the panel shows below the team list are
> shorter. For Admin it only says "manage users, channels, categories and
> bouquets"; in fact an Admin may do a lot more (see above).

### Permissions for staff

For a **Staff** account you set each area to **None**, **Read** or **Edit**:

| Area | Covers |
|---|---|
| **Lines & packages** | Customers, extending, access data |
| **Channels** | Channels, categories, bouquets, providers, EPG |
| **Movies & series** | Libraries, Movies, Series, 24/7 channels |
| **Requests & reports** | Title requests and problem reports of customers |
| **Live connections** | Who watches what; disconnecting viewers |
| **Servers** | Load balancers, system status |
| **Resellers** | Reseller accounts and their credits |
| **Payments** | Orders, credit packs, 11Pay setup |
| **Storefronts** | Shops with their pages and domains |
| **Settings** | Panel settings, notifications, logs |
| **Audit log** | Who changed what |

Keep in mind:

- "Dashboard and statistics are always visible."
- **Edit** includes **Read**.
- The **Payments** right also opens the storefronts.
- The **Resellers** right also shows the team list; staff cannot change anything
  there.
- No right opens the Owner's functions (team accounts, Backups, Updates, access
  codes, release channel and so on).
- New staff start with **Lines & packages** and **Requests & reports** set to
  edit and **Live connections** set to read.

Which permissions each page needs is listed at the end of every chapter in the section
"Who may do what?".

---

## 3. The team list

**Settings › Team** shows all team accounts: "Panel accounts of your team: owner,
admins, staff with limited permissions and read-only viewers."

| Column | Content |
|---|---|
| **Username** | Your own account carries the badge **You**. |
| **Role** | Owner, Admin, Staff or Viewer |
| **Status** | **Active**, **Disabled** or **Unverified** |
| **2FA** | **On** or **Off** |
| **Last sign-in** | or **Never signed in** |
| **Actions** | the menu per account (section 5) |

At the top you search by name. Below the table the roles are listed with their
descriptions.

---

## 4. Adding a team member

Only the Owner sees the button **New team member**. This is how you add
`support1` in the example:

1. Open **Settings › Team › New team member**.
2. Under **Role** choose **Staff** (the default). The description of the chosen
   role appears below.
3. Enter the **Username**: `support1`. 3 to 32 characters are allowed: letters,
   digits, `_`, `.` and `-`.
4. Under **Access** choose how the person gets their password:
   - **Send invitation** (default): "They receive an e-mail with a link (valid
     72 h) to choose their own password."
   - **Set password now**: "At least 10 characters. You pass the password on
     yourself."

   This choice only appears when e-mail sending is set up (chapter
   [Settings](./settings.md), E-mail). Otherwise you always set the password
   yourself.
5. Enter the **E-mail**. With an invitation it goes to this address; otherwise
   it is used "for password resets and notifications". The person can also sign
   in with the e-mail address instead of the username.
6. Under **Permissions** set for `support1`:
   - **Lines & packages**: **Edit**
   - **Requests & reports**: **Edit**
   - **Live connections**: **Read**
   - everything else: **None**
7. Optionally add **Notes**, e.g. "early shift". "Only your team sees them."
8. At the bottom a summary appears, e.g. "support1 receives an invitation at …".
   Click **Send invitation** or **Create**.

If sending works, the panel reports "Invitation sent to {email}." If it only says
"Saved.", the e-mail did not go out. The account exists anyway, but without a
password. Send the invitation again from the account's menu (section 5) once
e-mail sending works.

A password must be 10 to 72 characters long and must not equal the username or
the e-mail address. An invitation link is valid for 72 hours and works once.

---

## 5. Managing accounts

The **Actions** menu of an account has these entries. Your own account has none;
you edit it under **My Account**.

| Action | What happens |
|---|---|
| **Edit** | **Notes**, the switch **Disable account** and, for staff, the **Permissions** |
| **Make {role}** | changes the role at once, without asking. Owner only. |
| **Send invitation** | sends a new link to set a password (only with e-mail sending). Also works for active accounts, e.g. when someone forgot their password. |
| **Reset 2FA** | "Removes two-factor authentication from {name} (e.g. lost phone) and signs them out." All passkeys of the account are deleted as well. Only appears when 2FA is on. |
| **Disable account** | "{name} is signed out immediately and cannot sign in until re-enabled." Undo with **Enable account**. |
| **Delete** | "The account can no longer sign in. This cannot be undone." |

Good to know:

- You cannot demote, disable or delete your own account: "You cannot do this to
  your own account."
- When someone sets a new password through an invitation link, the panel signs
  out all their sessions and **deletes all their API keys**. Programs using those
  keys need new ones afterwards.
- After making an account **Staff**, check its **Permissions** under **Edit** and save
  them on purpose (section 9).
- For someone leaving the team, **Disable account** is better than **Delete**:
  their audit log entries stay clearly assigned, and you can enable the account
  again if needed.

---

## 6. My Account

You reach **My Account** at the foot of the menu on the left via your name and
role, and at the top right via your name. Every account only edits itself here, resellers too. The page is made
of cards, not tabs.

### 6.1 Profile

| Field | Meaning |
|---|---|
| **Username** | "Your name in the panel. You can also sign in with your e-mail." |
| **E-mail** | for password links and notifications |
| **Language** | "Also used for e-mails you receive from the panel." Saved straight away. |

You change the username and e-mail only with your **Current password**. The card
also shows your role, your last sign-in and since when the account exists.

### 6.2 Password

**Change password** asks for the **Current password**, the **New password** and
**Repeat password**. "At least 10 characters. A passphrase of several words works
well." A meter shows how strong the password is.

"Changing it signs you out on all other devices." Your API keys are kept.

### 6.3 Two-factor authentication (2FA)

"Protect your account with a code from Google Authenticator, Authy, 1Password and
similar apps."

1. Click **Enable 2FA**.
2. "Install an authenticator app".
3. "Scan this QR code with the app". If that does not work: "Cannot scan? Enter
   this key manually:"
4. "Enter the 6-digit code shown in the app" and click **Activate**. You have 10
   minutes for these steps.
5. The panel shows 10 **Recovery codes**: "Save these codes now (password
   manager or printout). They are shown only once and each works once." Copy or
   download them and click **I have saved them**.

When 2FA is on, the card shows how many codes are left. **New recovery codes**
replaces all old ones, **Turn off** switches 2FA off; both ask for your password.

If you lost both your phone and your codes, the Owner resets your 2FA under
**Settings › Team** (section 5).

### 6.4 Passkeys

"Touch ID, Face ID, Windows Hello, a phone or a security key – one per device." A
passkey signs you in without a password or replaces the code after the password.

1. Next to **Passkeys** click **Manage**.
2. **Add a passkey**, choose a **Name** ("So you know which device it is"),
   enter your password and **Create the passkey**.
3. Your device asks for your fingerprint, face or PIN.

If you have no recovery codes yet, the first passkey gives you 10. **Remove**
deletes a passkey, also with your password. Passkeys cannot be renamed in the
panel.

### 6.5 Other sessions

**Sign out other sessions**: "Sign out every other browser and device that uses
your account." "You stay signed in on this device." There is no list of
sessions.

### 6.6 API keys

"For your shop, billing system (e.g. WHMCS) or scripts. A key never has more
permissions than your account." Next to it, **API documentation** opens the
description of all interfaces inside the panel.

In the example you create a key for your billing system:

1. Click **New API key**.
2. Enter a **Name**, e.g. `Billing`: "Where the key is used, so you can
   recognise it later."
3. Under **What the key may do** choose a preset (table below). For WHMCS that
   is **WHMCS / provisioning**.
4. Optionally, under **Allowed IP addresses**: "One IP or CIDR range per line,
   e.g. your WHMCS server. Empty = any address. Calls from other addresses are
   refused and logged in the audit log."
5. Under **Expires** choose how long the key works: **Never** (default),
   **30 days**, **60 days**, **90 days** or **1 year**. "After this time the key
   stops working and calls with it are refused. You get an e-mail when a key in
   use ends within 7 days."
6. **Create** and copy the key: "Copy the key now – it is shown only once.
   Treat it like a password."

| Preset | What the key may do |
|---|---|
| **Full** (default) | "Everything your account may do, including sub-accounts, credit transfers and webhooks." |
| **WHMCS / provisioning** | "For a billing system: create, change, renew and delete lines, read packages and the credit balance. No sub-accounts, credit transfers or webhooks." |
| **Read only** | "Reads everything your account may see; changes nothing." |
| **Custom** | "Only the scopes ticked below." |

Behind the presets are the scopes, which you can also tick one by one:

| Scope | Allows |
|---|---|
| `lines:read` | "List lines and read their details and access data" |
| `lines:write` | "Create, change, renew and delete lines (charges credits)" |
| `packages:read` | "Read the packages" |
| `credits:read` | "Read the credit balance" |
| `account:read` | "Read everything else your account may see: statistics, connections, audit log, tickets …" |
| `account:admin` | "Change everything else: sub-accounts, credit transfers, webhooks and the rest of the panel your account may use (includes reading it)" |

The list shows the start of each key, its preset, **IP limited ({n})** if it
has an allow-list, **Expires {date}** if it has an end (yellow in its last
week, **Expired** in red once it ended), and "last used {time} from {ip}" or
"never used". The pencil (**Edit key**) changes the scopes, the addresses and
the expiry (**Keep** leaves it as it is; a new time counts from today); the key
stays the same.
**Revoke** blocks a key at once: "Programs using this key stop working
immediately."

Keys from before the scopes keep working: a former read-only key is now **Read
only**, every other one **Full**.

Good to know:

- An expired key gets "This API key has expired. Give it a new expiry or
  create a new one in My Account › API keys." (in the API: `key_expired`). Give it a new time under
  **Edit key** and it works again.
- A key that calls something outside its scopes gets "This API key may not do
  this: it needs the scope {scope}." A call from an address outside the list
  gets "This API key may not be used from {ip}." and is recorded in the audit
  log.
- For resellers, the API can be switched off by the operator or by the account
  above. The card then shows "The API is switched off for your account, so
  your keys do not work. Ask the account above you or the panel team." More in
  the chapter [API & WHMCS](./api-and-whmcs.md#_13-switching-the-api-on-and-off).
- Resellers also find the **Low credit alert** on this card: below the number
  of credits set there, they get an e-mail and the `credits.low` webhook. More
  in the chapter [API & WHMCS](./api-and-whmcs.md#low-credit-alert).
- Up to 20 keys per account, each with at most 300 requests per minute.
- Keys do not expire. Revoke them when you no longer need them.
- What a program changes with a key appears in the audit log under your name
  with the addition "(API: name of the key)".
- You create keys only in the browser, not with another key.
- If you reset your password through a link from an e-mail, all keys are gone
  (section 5).

### 6.7 Webhooks

"Your server is called when lines are created, extended or expire, orders are
paid … (signed with HMAC-SHA256)."

1. Click **Add webhook**.
2. Enter the **URL** of your server: "A public http(s) address; addresses in the
   server's own network are refused."
3. Optionally a **Note**.
4. Under **Events** choose what the panel calls for. "None selected = every
   event."
5. Leave **Enabled** on and save.
6. The **Signing secret** is shown only once. Copy it into your program.

The events:

| Event | When |
|---|---|
| `line.created` | a line was created, also by a purchase in the shop (then with the order's reference in `order`) |
| `line.updated` | a line was changed |
| `line.extended` | a line was extended; for a purchase in the shop `order` holds the order |
| `line.deleted` | a line was deleted |
| `line.expiring` | a line expires in 7, in 3 and in 1 day (`days_left`); each is sent once, and none in the first half of a line's time |
| `line.expired` | a line expired |
| `line.suspended` | a line was suspended |
| `line.unsuspended` | a suspended line was switched on again |
| `credits.low` | a line charge (create, renew or package change, in the panel or through the API) took the balance below the alert threshold; once per crossing, not for shop orders or credit transfers |
| `order.paid` | an order was paid |
| `order.pending` | a manual order waits for payment |
| `customer.registered` | a customer registered |
| `ticket.created` | a support ticket was opened |
| `ticket.answered` | a support ticket was answered (not for internal notes) |
| `channel.down` | a channel is down; once per outage, together with the alert, so a short drop sends nothing |
| `channel.up` | the outage is over; `reason` says how: `playing` (it runs again), `off` (stopped, switched off or deleted) or `quiet` (no new failure for a day) |
| `server.down` | a stream server does not respond, together with the alert |
| `server.up` | the stream server responds again, or was removed from the panel |

Every call carries the headers `X-IPTVOS-Event`, `X-IPTVOS-Delivery` and
`X-IPTVOS-Signature` (HMAC-SHA256 with the secret). If your server does not
answer successfully, the panel tries twice more, after 30 seconds and after
5 minutes. A repeated call can therefore arrive after a later event: `created`
in the call says when it happened, and `X-IPTVOS-Delivery` stays the same for
every attempt. No more attempts follow once the webhook is switched off or
deleted, or its account is disabled. A server that answers slowly does not
hold up the other webhooks; up to 5,000 events wait for one webhook.

Waiting events and attempts survive a restart of the panel; events older than
24 hours are dropped. A call the restart interrupted is made again, so the same
event can arrive twice: compare `X-IPTVOS-Delivery`.

Per webhook there is:

- **Test**: sends a `ping` event and reports "Delivered (HTTP {status})" or "Not
  delivered: …".
- **Deliveries**: the last 50 calls with their result.
- **New secret**: creates a new secret; the old one stops working.
- **Delete**.

Each account can create up to 20 webhooks. The webhooks of a disabled account
get no events. A reseller's webhooks get the events of their own
lines and of the lines below them, and of the tickets they may read; the team's
webhooks get all events. The channel and server events are for the team only and
are not offered to resellers. A staff account gets channel, server and ticket
events only with the right **Channels**, **Servers** or **Requests & reports**. A ticket
event holds the subject and the status, not what was written. The team
also sees the resellers' webhooks in this card, the **Viewer** role does not.

The card loads the list through the **Settings** area. Staff without that right
cannot add webhooks here.

### 6.8 For resellers

Resellers see the same cards plus their business details (company, DNS), their
credits with history and their branding. More in the chapter
[The reseller panel](./reseller-panel.md).

---

## 7. The audit log

**Settings › Audit Log**: "Every change in the panel and every sign-in: who,
what, when, from where. Passwords and keys are never stored."

It records:

- every change made through the panel or the API,
- sign-ins, failed sign-ins and failed 2FA codes, sign-outs, and added and removed
  passkeys.

Simply looking, e.g. opening a list, is not recorded.

Above the list a card shows the log as a whole:

| Figure | Meaning |
|---|---|
| **Entries** | How many entries the log holds. |
| **Size** | How much space it takes in the database. |
| **Oldest** | The date of the oldest entry. |
| **Kept** | How long entries are kept, e.g. "90 days" or "forever". **Change** opens **Settings › Data & logs**. |

Each entry shows user, role, action, target and time. If an entry only stored
the target's number, the list shows the target's current name in italics ("Its
name now (the entry had only its number)"). A change to many items at once
shows how many it touched, e.g. "(25 items)".

A click opens the details:

- the data sent; fields such as passwords appear there as `***`,
- date and time, IP and HTTP status ("IP {ip} · HTTP {status}"),
- the request, i.e. method and path, e.g. `POST /api/admin/lines`,
- the browser or app it came from, e.g. "Chrome · Windows".

This is how you find out what `support1` did in the example:

1. Open **Settings › Audit Log**.
2. Under **All users** choose `support1`.
3. In the period field (at first **Any time**) choose **Last 24 h**.
4. Optionally choose e.g. **Lines** under **All areas**, or use "Search user,
   action, target, IP" at the top.

Each page holds 100 entries; you page with **Newer** and **Older**. Between
them is "Page {page} of {pages} · {n} entries"; {n} counts the entries that
match your filters.

### How long entries are kept

Under **Settings › Data & logs** you set for **Audit log** how many days entries
are kept. The default is 90 days; "0 days = keep forever." The panel deletes older
entries every 6 hours. Only the Owner can use **Empty this log**. More in the
chapter [Settings](./settings.md), section 11.

The Owner can also delete entries right on the **Audit Log** page: in the field
next to the figures choose **Older than 30 days**, **Older than 90 days**,
**Older than 180 days**, **Older than 365 days** or **Every entry**, then click
**Delete** and confirm. "The entries are deleted for good. A note that the log
was cleaned up stays in it."

---

## 8. Who may do what?

| Action | Owner | Admin | Staff | Viewer |
|---|---|---|---|---|
| View the team list | ✓ | ✓ | area **Resellers**, read | ✓ |
| Create team accounts, change roles and permissions | ✓ | – | – | – |
| Disable or delete team accounts, **Reset 2FA** | ✓ | – | – | – |
| **My Account**: profile, password, 2FA, passkeys, API keys | ✓ | ✓ | ✓ | ✓ |
| **My Account**: webhooks | ✓ | ✓ | area **Settings**, edit | – |
| View the audit log | ✓ | ✓ | area **Audit log** | – |
| Set retention | ✓ | ✓ | area **Settings**, edit | – |
| Empty the audit log, delete old entries | ✓ | – | – | – |

An API key never has more permissions than the account it belongs to; its scopes can
only narrow them down (with **Read only**, only the read permissions).

---

## 9. Frequently asked questions

**My new colleague did not get an invitation.**
Check under **Settings › E-mail** that sending works, then choose **Send
invitation** in their account's menu. The link is valid for 72 hours. If you only
saw "Saved." when creating the account, the first e-mail did not go out.

**A staff member does not see a menu entry.**
They lack the right for that area. Open **Edit** on their account and set the area
to **Read** or **Edit**.

**I made an account Staff. Which permissions does it have now?**
After a role change the account usually has no saved permissions yet, and so no area.
The **Edit** dialog, however, shows the default for new staff (edit Lines &
packages and Requests & reports, read Live connections). These permissions only apply
once you save. So set them on purpose and save.

**A team member lost the phone with their authenticator app.**
They sign in with a recovery code or a passkey. If neither works, you as the
Owner choose **Reset 2FA** on their account. They then set up 2FA again under
**My Account**. Their passkeys are deleted as well.

**An account only uses passkeys and lost the device.**
With the first passkey the account received 10 recovery codes; it uses one after
the password. **Reset 2FA** only appears for accounts with 2FA switched on; for
passkey-only accounts the panel has no such entry.

**My program suddenly cannot get in with its API key.**
The key was revoked, or the account's password was reset through a link from an
e-mail. Create a new key under **My Account › API keys**.

**A viewer gets "Your role does not allow this action." on the audit log.**
The audit log is closed to viewers, even though the menu entry appears. Give the
account the role **Staff** with the **Audit log** right.

**Who deleted this channel?**
Open the audit log, choose **Channels** under **All areas** and search for the
channel's name. The entry shows user, time and IP.
