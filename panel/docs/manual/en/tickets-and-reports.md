---
description: "Answer and escalate tickets in IPTV OS, set rules and response times, reply by e-mail, and handle problem reports and the status page."
---

# Tickets and problem reports

Customers, resellers and the team write **Tickets** when something does not
work or a question is open. **Problem Reports** are shorter: a channel, movie or
series does not play properly, nothing more. This chapter shows both, plus saved
replies, rules, response times, replies by e-mail, the status page and the
knowledge base.

The running example: in the evening the customer with the line `muster-kunde`
writes that “Muster Kino HD” keeps freezing. The line belongs to the top-level
reseller “Muster Media”.

In the menu you find both under **Support & Reports**: **Tickets** and
**Problem Reports**. Resellers see the same two entries at the top of their
menu (chapter [The reseller panel](./reseller-panel.md)).

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Customer ticket** | A ticket a customer opens in the customer area. It goes to the account that owns their line. |
| **Escalation** | A ticket an account sends to the account above because it cannot solve it alone. |
| **Handler** | Whoever answers the ticket: the account that owns the line, or for an escalation the account above. |
| **Internal note** | An entry in the ticket the requester does not see. |
| **Saved reply** | A ready-made answer you insert with one click. |
| **Rule** | An automation: when a ticket arrives or waits too long, set the priority, answer, remind … |
| **SLA** | How fast a ticket should get its first answer and its solution. |
| **Incident** (status page) | A known problem affecting many customers. It is shown on the status page. |
| **Problem report** | A short “this does not work” about a channel, movie or series. |

In short:

> **Tickets always go one account up: customer → owner of the line → the
> account above it → … → team. Whoever escalates a ticket stays responsible for it;
> the answer comes back to them.**

---

## 2. Who writes to whom?

| From | To |
|---|---|
| Customer (customer area) | the account that owns their line; for the team's own lines directly the team |
| Reseller with an account above it | that account (one level up, however deep the tree is) |
| Top-level reseller | the operator's team |
| Team | top-level resellers only |

So the team answers escalations of the top-level resellers and customer tickets of
lines that belong to the team itself. Customer tickets in the resellers'
accounts the team can read under **All tickets**, but not answer.

Customers never see which account answers them. They see the brand name of the
line owner, and they do not see escalations either.

---

## 3. The tickets page

### 3.1 The tabs

| Tab | Team | Reseller | Content |
|---|---|---|---|
| **Inbox** | ✓ | ✓ | Tickets you answer |
| **My requests** | – | ✓ | What you sent up yourself |
| **My tree** | – | ✓ | Tickets in all accounts below you, read only |
| **All tickets** | ✓ | – | All tickets of the panel, to read along |
| **Status page** | ✓ | read | Incidents, see section 9 |
| **Knowledge base** | ✓ | read | Help articles, see section 10 |
| **Statistics** | ✓ | ✓ | Numbers on your tickets, see section 11 |
| **Saved replies** | ✓ | ✓ | see section 5 |
| **Rules** | ✓ | ✓ | see section 6 |
| **Settings** | owner, admin | – | Categories, response times, support hours |

The number in the menu and on **Inbox** counts open tickets. A dot shows that
something is unread. For resellers the number in the menu also counts unread
answers in **My requests**.

### 3.2 The list

At the top you filter by status: **Active** (default: open, waiting and
escalated), **Open**, **Waiting for reply**, **Escalated**, **Resolved**,
**Closed** and **All**. Next to it are **All categories**, **All priorities**
and, in the team's inbox, **Everyone** / **Mine** / **Not assigned**. With
**Overdue only** you see only tickets whose response time has run out.

The search finds subject, line, e-mail, reply texts and the number
(e.g. `#42`).

The columns are **#**, **Subject** (below it **Customer** or **Escalation**),
**Category**, **Assigned to** (team inbox only), **Priority**, **Status**,
**SLA** and **Last activity**. The list shows 50 tickets first. If there are
more, **Show more** below it loads the next ones. The filters stay when you open a
ticket and come back to the list.

| Status | Meaning |
|---|---|
| **Open** | The requester wrote last, it is your turn. |
| **Waiting for reply** | You answered and are waiting for the requester. |
| **Escalated** | You sent the ticket up and are waiting for the answer from there. |
| **Resolved** | Done. If the requester writes again, it is open again. |
| **Closed** | Finally closed, see section 7.4. |

The priority (**Low**, **Normal**, **High**, **Urgent**) is shown as a badge
only when it is not **Normal**. The **SLA** column says “Answer in {d}”, “Solve
in {d}”, “Overdue {d}” or **Paused**. With less than an hour left the badge
turns yellow.

### 3.3 A new ticket

**New ticket** sends a request to the account above you (“Your ticket goes to
{name}.”). The team can only write to top-level resellers and picks one under
**Top-level reseller**.

1. Choose the **Category**. It also sets the default **Priority**.
2. **Channel**: some categories need it (“This category needs the channel.”).
   Resellers only see channels their lines can watch.
3. **Subject** (at most 200 characters) and **Message** (at most 10,000
   characters).
4. With **Attach** up to 5 files: images, videos, text or PDF.
5. **Send**.

> **Caution:** Do not write passwords into a ticket. The panel replaces
> passwords in the text automatically, also in playlist links, and marks the
> spot with “credentials removed”. A customer who pastes their link does not
> give away their password.

---

## 4. Working on a ticket

### 4.1 Replies and notes

At the bottom of the ticket you write to the requester in the **Reply** tab, or
only for you and your team in the **Internal note** tab. With **Insert a saved
reply …** you add a ready-made answer.

Under **Status after sending** you choose what happens next. The default is
**Waiting for reply**; you can also resolve the ticket right away, leave it open
or close it. **Send** sends the answer, **Add note** saves the note. Ctrl +
Enter sends as well. If you leave the ticket with text not sent, the panel asks
"Leave without saving?"; customers are asked the same in their area.

On the right, in **Details**, you change **Status**, **Priority**,
**Category**, for the team also **Assigned to**, and tags. It also shows
customer, e-mail, channel, device, **Created**, **First answer**, the SLA due
times and the customer's **Rating**.

### 4.2 The line card

For customer tickets a card of its own shows the line, switchable between
**now** and **when opened**: status, **Expires**, **Connections now**,
**Owner**, **ISP lock**, **Countries**, the state of the channel (**running**,
**on a backup source**, **failing**, **down**), **Refused lately** with the
reason and **Recent addresses**.

You fix the most common problems right there: **Enable line**, **Reset ISP
lock**, **Allow VPN** and **Line settings**. For example, you see at once that
the customer is watching from a different network and is refused by the ISP
lock (chapter [Lines](./lines.md)).

### 4.3 Escalating

If you are stuck, click **Escalate to {name}**:

1. Under **What do you need from them?** describe what you need to know, e.g.
   “Channel X freezes for several customers since 18:00 – is the source down?”.
2. **Share the conversation with the customer (read only)** is preselected for
   customer tickets. The account above then sees the public answers, but no
   internal notes.
3. Choose the priority and **Escalate**.

The panel creates a new ticket at the account above you. Your ticket shows
**Escalated** in the meantime. Once the escalation is resolved, the history
says “The escalation was resolved” and your ticket is **Open** again. You keep
answering the customer yourself; they do not see the escalation.

The team has no account above it and cannot escalate.

### 4.4 Resolve, close, reopen

- **Resolve** (handler) or **Close** (requester) ends the ticket.
- **Reopen** brings a resolved or closed ticket back.
- Once a ticket is resolved or closed, the requester can rate the answer with 1
  to 5 stars. With 1 or 2 stars the handler gets a message.

The **History** at the bottom of the ticket shows every change, automatic ones
too, e.g. “Rule applied: {name}” or “SLA missed”. If an e-mail could not be sent,
it says why in one sentence, e.g. “The mail server cannot be reached.”

### Example: “Muster Kino HD” freezes

1. `muster-kunde` opens a ticket in the customer area in the category
   “Channel not working” with the channel “Muster Kino HD”. It lands in the
   **Inbox** of “Muster Media”.
2. In the line card “Muster Media” sees: the line is active, the channel is
   **failing**. The reseller cannot fix that alone.
3. **Escalate to the operator**, share the conversation, **Escalate**. An
   **Escalation** appears in the team's inbox.
4. The team switches the channel's source and answers “Source replaced, please
   test again”, status **Resolved**.
5. At “Muster Media” the ticket is **Open** again. The reseller writes to
   the customer and sets **Status after sending** to **Resolved**.

---

## 5. Saved replies

“Ready-made answers. Placeholders are filled in when you insert them.”

**New reply** opens a form with **Title** (at most 100 characters), category and
**Text**. The panel fills in these placeholders when you insert the reply:

| Placeholder | Becomes |
|---|---|
| `{customer_name}` | the customer's name |
| `{line_username}` | the line's username |
| `{expiry_date}` | the line's expiry date |
| `{package}` | the line's package |
| `{ticket}` | the ticket number, e.g. `#42` |

The team's saved replies belong to the whole team. Every reseller account has
its own and can also use the team's (badge “from the operator”), but cannot
change them.

> **Caution:** When a rule sends a saved reply (section 6), it only fills in
> `{customer_name}`, `{line_username}` and `{ticket}`. `{expiry_date}` and
> `{package}` then reach the customer unchanged. Use them only in replies you
> insert by hand.

---

## 6. Rules

“Rules do routine work: set priorities, tag, answer or remind you, when a
ticket arrives or waits too long.”

A rule has three parts:

**When**

| Trigger | When |
|---|---|
| **A ticket is created** | at once |
| **The requester replies** | on every reply of the requester |
| **A ticket stays unanswered** | The ticket is open, the requester wrote last, and **After** … minutes there was no answer. |
| **The requester does not reply** | The ticket is still waiting for the requester **After** … minutes. |
| **A ticket is resolved** | when it is resolved |

The two timed triggers take at least 5 minutes, default 60. The panel checks
them every minute.

**Only if all of these match**: type, category, priority, channel (**Web** or
**E-mail**) and **Subject or text contains**.

**Then**: up to 10 actions out of **Set priority**, **Set category**, **Add
tag**, **Assign to** (team only), **Set status**, **Send saved reply**, **Add
internal note** and **Notify me**.

Good to know:

- Each rule runs only once per ticket and trigger. Rules do not trigger other
  rules.
- The team's rules only apply to tickets the team answers; a reseller's rules
  only to theirs.
- **Send saved reply** sends the answer as “Automatic message” and sets the
  ticket to **Waiting for reply**. It counts as the first answer for the SLA.
- **Notify me** sends the team a message through the notification channels, and
  a reseller an e-mail.
- The list shows how often each rule was applied (“Applied {n}×”).

### Example

Tickets that mention “buffer” should get high priority and the link to the help
article right away:

1. **New rule**, name “Buffering”.
2. **When**: **A ticket is created**.
3. **Subject or text contains**: `buffer`.
4. **Then**: **Set priority** → **High**, **Add action** → **Send saved
   reply** → your reply with the link from the knowledge base.

---

## 7. Settings

Only owners and admins see the **Settings** tab.

### 7.1 Categories

“What customers and resellers choose when they open a ticket. Fields can be
required per category.”

| Field | Meaning |
|---|---|
| **Name (English)** | The category's name. It is shown in every language except Turkish. |
| **Name (Turkish)** | The name for Turkish customers |
| **Short description** | At most 300 characters |
| **For** | **Everyone**, **Customers only** or **Resellers only** |
| **Priority** | The priority new tickets of this category start with |
| **Order** | Position in the list |
| **needs the channel**, **needs the device** | Without a channel or device the ticket cannot be sent. |
| **active** | Disabled categories can no longer be chosen. |

Eight categories are prepared, e.g. “Channel not working” (high, with channel
and device), “Cannot log in” and “Credits & billing” (resellers only). If you
delete a category, the tickets keep their text and only lose the category.

### 7.2 Response times (SLA)

“Sets how fast a ticket must get its first answer and its solution.”

A policy has a name, applies to a type, a priority and/or a category, and sets
**First answer within** and **Solution within** in minutes. With **Count
business hours only**, nights and weekends do not count. Prepared are:

| Priority | First answer | Solution | Counts |
|---|---|---|---|
| Urgent | 30 min | 4 h | round the clock |
| High | 2 h | 24 h | round the clock |
| Normal | 8 h | 2 days | business hours |
| Low | 24 h | 5 days | business hours |

If several policies match, the most specific one applies: a matching category
weighs most, type and priority count the same. On a tie the policy higher up in
the list wins.

The clock runs from the moment the ticket is opened. While a ticket is
**Waiting for reply**, the solution clock is paused; the deadline for the first
answer keeps running. When a deadline passes, the history shows it and the
handler gets a message.

> **Caution:** If you change a ticket's priority or category, the panel
> recalculates the deadlines from the moment the ticket was opened. Pauses
> before that no longer count.

### 7.3 Support hours

“For policies that count business hours”. With **Use support hours** you set
**Open** from … to … per day, default Monday to Friday 09:00–18:00. The panel's
time zone applies. When the switch is off, every hour counts, also at night.

### 7.4 Rules (numbers)

| Field | Default | Range | Meaning |
|---|---|---|---|
| **Close resolved after** | 3 days | 0–60 (0 = never) | Resolved tickets then become **Closed**. The panel checks every 15 minutes. |
| **Reopen by reply within** | 14 days | 0–365 | For this long a reply from the requester reopens a closed ticket. After that they must open a new one. |
| **Customer tickets per line** | 5 per 24 hours | 1–100 | Protection against spam |
| **Largest attachment** | 5 MB | 1–20 | per file |

Only the owner can change these numbers.

---

## 8. Replies by e-mail

The panel also sends every answer in a ticket by e-mail. Whether the other side
can simply reply to that e-mail depends on how mail is sent (**Settings ›
E-mail**):

- You set up a support mailbox under **Settings ›
  E-mail › Incoming mail**: **Read replies from the mailbox**, **Address**,
  **IMAP server**, **Port** (default 993), **Encryption**, **Folder**,
  **User** and **Password**. **Test** checks the connection. Only the owner can
  save, and only the owner sees what the mail server answered word for word;
  other team accounts read the reason in plain words.
- Without one, the e-mail tells the recipient to reply through the link.

The panel reads the mailbox every minute, at most 50 new e-mails per round, and
marks every e-mail it reads as read. So use an address of its own such as
`support@your-domain`, not your personal one. If the panel stops or its
database does not answer while it reads, the e-mail stays unread and comes in
the next round.

The panel recognises which e-mail belongs to which ticket by a tag in the
subject (e.g. `[#42-…]`) or, with **Plus addresses**, by the address
(`support+t42-…@`). Quoted text below the line “##- Please reply above this
line -##” is cut off, attachments are kept.

Only e-mails from the requester and from the handler are accepted. Anything else
shows up in the history as “E-mail from {from} refused (not part of the
ticket)”.

---

## 9. Status page and incidents

### 9.1 Incidents

“Known problems affecting many customers. New tickets about these channels are
linked automatically, and customers see a notice before they write.”

**New incident** creates one:

| Field | Meaning |
|---|---|
| **Title** | e.g. “Sports channels buffering” |
| **Severity** | **Minor (light green)**, **Disruption (yellow)** or **Critical (red)**, as it appears on the status page |
| **Message for customers** | What is known and when it will be fixed. Customers see it in their support area. |
| **Affected channels** | Empty means: the whole service. |
| **Message when fixed** | sent to every open linked ticket; empty = default text |
| **Resolve by itself** | “As soon as all affected channels run normally again (checked every 5 minutes).” Only with channels. |
| **Answer linked tickets** | Customers get the message by e-mail as soon as the incident is resolved. |

What happens:

- New **customer tickets** about an affected channel are linked to the
  incident (“Part of a known incident”). An incident without channels applies to
  all customer tickets.
- **Mark as resolved** resolves every open linked ticket. With **Answer linked
  tickets** they get the resolution message first.
- If 3 or more customers report the same channel within an hour and there is no
  incident for it yet, the panel asks you through a notification whether you
  want to open one.
- If a component of the status page fails long enough – a stream server, the
  live channels, the panel itself (by default 10 minutes and three checks) –
  the panel opens an incident itself, marked **automatic**: "Europe 1: outage"
  (**Critical**) or "…: partly unavailable" (**Disruption**). It closes after
  two good checks. Chapter [Status page & maintenance](./status-page.md).
- If channels have a frozen picture or no sound for 3 minutes, the panel opens
  one **automatic** incident (**Minor**) that lists these channels. The list
  follows the channels; the incident closes when none is left.

Resellers can only view the team's incidents. Their customers see them in the
support area when their lines are affected.

These incidents are something different from the **Incidents** under
**Monitor** (chapter [Incidents & restream](./incidents-and-restream.md)): those
are for your team, the ones here are for your customers.

### 9.2 The public status page

Under **Settings › Public status page** you switch the **Public status page**
on or off (default: on). It lives at `/status` of your panel and needs no
sign-in: the state of every component with 90 days of bars, maintenance
announced ahead, the open incidents with your public updates and the ones
resolved in the last 30 days. Chapter [Status page & maintenance](./status-page.md).

The **Report a problem** button on the status page opens a new customer ticket.

---

## 10. Knowledge base

“Articles and device guides for the help center. Customers see suggestions while
they write a ticket.”

**New article** opens the editor:

- **Type**: **Article** or **Device guide**.
- Category, **For** (everyone, customers only, resellers only) and **Order**.
- **Title** and **Text** in Markdown (`# Heading`, `- list`, `**bold**`,
  links). **Preview** shows the result.
- In device guides the panel fills in `{server}`, `{portal}` and `{username}`
  with the data of each customer.
- Besides the main language there is a Turkish version. All other languages see
  the main version.
- **Published**: only then do customers and resellers see the article.

Customers find the articles in the customer area in the **Help center**. While
they write a ticket, the panel suggests matching articles by subject and
category (“These articles might help”). Each card shows how often the article
was read and how it was rated. Six guides are prepared, e.g. for common player
apps, MAG boxes and against buffering.

---

## 11. Statistics

The **Statistics** tab shows for 7, 30 or 90 days: **New** (with “{n}
resolved”), **Unresolved**, **First answer** and **Until resolved** (each as the
median), **Escalated** and **Replies by e-mail**. Then come the charts **New and
resolved per day**, **By category**, **By priority**, **Most reported
channels** and **Per account**.

Under **Service quality** you find **First answer in time**, **Solved in
time**, **Overdue now** (with **Show** to the list), **Satisfaction** from the
ratings, the **Incidents** in the period and the **Latest ratings**.

The team sees all tickets of the panel, a reseller the tickets they and the
accounts below them answer.

---

## 12. Problem reports

“Problems reported by resellers and lines. Same problems are grouped.”

### 12.1 How reports come in

- **From the app**: apps signed in with the line can report a channel, movie,
  series or episode directly.
- **From the panel**: resellers and the team click **Report problem**, choose
  channel, movie, series, episode or other under **Concerns**, the reason under
  **Problem** and enter the name. **Details (optional)** takes up to 1000
  characters. **Send report** sends it.

The reasons are **Does not play**, **Buffering / stutters**, **Wrong audio /
language**, **Bad quality**, **Wrong TV guide**, **Wrong content**, **Episode
missing** and **Other**. Every report sends the team a notification. Each
reporter can send at most 30 reports in 24 hours.

The customer area in the browser has no report form. There, “Report a problem”
leads to a ticket.

### 12.2 Handling reports

At the top you filter by **Open** (team default), **In progress**,
**Resolved**, **Rejected** and **All**. Each row shows the target, the reason,
who reported it and the message. “Reported {n}×” shows how many open reports
there are for the same target.

A click opens the dialog:

1. **Status**: **In progress**, **Resolved** or **Rejected**.
2. **Reply (optional)**, at most 500 characters.
3. **Apply to all {n} identical reports** if you want to handle all equal
   reports at once.

Resellers only see their own reports and the reply. Only the team can change the
status.

> **Caution:** At the moment every open report with the same target counts as
> “identical”. For reports from the panel that is every report of the same
> kind, e.g. all reports about **Channel**, whatever the channel and the reason.
> Check the number before you switch on **Apply to all …**.

---

## 13. Who may do what?

| Action | Owner, admin | Staff | Viewer | Reseller |
|---|---|---|---|---|
| Read and answer tickets | ✓ | area **Support** | read only | their own and their customers' |
| Saved replies, rules | ✓ | area **Support**, write | read only | their own |
| Categories, response times, support hours | ✓ | – (tab not visible) | – | – |
| Numbers under **Rules** (section 7.4), saving the mailbox | owner only | – | – | – |
| Edit incidents, knowledge base | ✓ | area **Support**, write | read only | read only |
| Send problem reports | ✓ | area **Support**, write | – | ✓ |
| Handle problem reports | ✓ | area **Support**, write | read only | – |

---

## 14. Frequently asked questions

**Why can I see a customer's ticket but not answer it?**
The line belongs to a reseller. Customer tickets stay with the owner of the
line; the team only reads them under **All tickets**. If the reseller needs
help, they escalate to the account above.

**Does the customer see that I escalated?**
No. They still only see you or your brand name.

**A customer wrote their password into the ticket.**
The panel replaces it automatically and shows “credentials removed”.

**A ticket closed by itself.**
Resolved tickets close after the number of days in **Close resolved after**
(default 3 days). If the customer replies within **Reopen by reply within**,
it is open again.

**Customers reply by e-mail, but nothing arrives in the ticket.**
With your own mail server you need a support mailbox under **Settings › E-mail
› Incoming mail**. Also check that the e-mail comes from the requester
themselves; the panel refuses other senders.

**What is the difference between a problem report and a ticket?**
A problem report is a short notice without a conversation, collected per
channel or title. A ticket is a conversation with answers, escalation and
deadlines.
