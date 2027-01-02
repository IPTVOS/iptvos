---
description: "The public status page of IPTV OS: automatic checks per component, when a problem becomes public, maintenance announced ahead, feeds and the settings."
---

# Status page and maintenance

Your panel has a public status page at `/status`. Customers see there whether
the service works, what is planned and what went wrong lately – without
signing in. The panel checks every part of the service itself; you announce
maintenance ahead and explain problems in your own words.

The running example: the load balancer the panel lists as `lb-fra-1` (public
name "Europe 1") does not answer at 02:10 at night; on Saturday the panel
gets an update between 02:00 and 03:00.

---

## 1. The terms in one sentence

| Term | What it is |
|---|---|
| **Component** | A part of the service the page shows on its own: the panel, each stream server, live channels, movies and series, the TV guide, the shop. |
| **Check** | The panel tests every component, by default every 5 minutes. |
| **Public name** | What customers read for a component ("Europe 1"). A stream server never shows its host name, address, port, version or an error text. |
| **Outage** / **Partly unavailable** | A component that does not work at all / only in part, shown once the problem lasted. |
| **Maintenance** | Planned work, announced ahead; its components show **Maintenance** instead of a problem. |

In short:

> **Your team hears of a problem at the first failed check. Customers see it
> only when it lasts (10 minutes and three checks). Two good checks end it.**

---

## 2. What the page shows

From top to bottom:

- the overall state: **All systems running**, **Some services are partly
  unavailable**, **Partial outage**, **Major disruption** or **Maintenance in
  progress**, with the time of the last update and how often the panel checks;
- running and announced maintenance with a countdown ("ends in 1 h 9 min",
  "starts in 2 d 3 h"), its text and the components it affects;
- open incidents with your public updates;
- every component you show, with its state, its availability in per cent and
  one bar per day for the last 90 days (30 on a phone). A day's bar takes the
  worst state of the day; hovering it shows the minutes;
- the incidents of the last 30 days and how long they lasted;
- the way to help: **Help center** and **Report a problem**;
- the feeds: **Atom**, **RSS** and **JSON** (`/api/status/feed.atom`,
  `/api/status/feed.rss`, `/api/status`).

The page follows the visitor's language and your panel's name and logo, has a
light and a dark look (the moon and sun button) and works on a phone.

**Availability** counts the minutes of **Outage** against the time that was
not maintenance: a planned window does not lower it, and **Partly
unavailable** counts as available.

---

## 3. The checks

| Component | What the panel checks | Problem |
|---|---|---|
| **Panel and customer area** | its database and its cache answer | **Outage** when one does not |
| each stream server ("Playback 1" until you name it) | its agent is connected, its play port answers from outside, its agent is new enough to get viewers, how many of its channels run | **Outage** when away, the port does not answer or the agent is too old; **Partly unavailable** when more than a tenth of its channels are down |
| **Playback** (all servers together) | the servers above | **Outage** when none works, **Partly unavailable** when one has a problem |
| **Live channels** | channels that should run against those that are down | **Outage** when all are down or no server is up, **Partly unavailable** above a tenth |
| **Movies and series** (only with a library) | a stream server is up to serve them | **Outage** when none is |
| **TV guide** (only with guide sources) | the guide of every source still has programmes ahead. A failed import alone does not count, nor does a source of IPTV OS EPG whose trial or subscription has ended | **Partly unavailable** |
| **Shop** (only when the shop is on) | its payment server (11Pay, when active) answers | **Partly unavailable** |

Components appear by themselves: a new load balancer gets its row with the
next check, a removed one leaves the page (its history stays for the bars).

### 3.1 When a problem becomes public

The example, with the default settings (every 5 minutes, public after 10
minutes):

| Time | Check | Your team | The page |
|---|---|---|---|
| 02:10 | 1st failed | an incident under **Monitor › Incidents** and its notifications | Europe 1: operational |
| 02:15 | 2nd failed | – | operational |
| 02:20 | 3rd failed, 10 minutes | a note "Shown on the public status page" | **Europe 1: Outage**, an incident "Europe 1: outage" |
| 02:25 | good | – | still Outage |
| 02:30 | good | the incident ends | operational; the incident is fixed |

A problem shorter than that stays with your team: the page never shows it.

If a component goes away while it fails – you delete the server, switch the
shop off –, the next check ends its incidents. A component the panel cannot
look up at the moment stays as it is.

If something noticed the problem before the check – the server's agent went
away, its play port, a certificate, a full disk (chapter [Servers](./servers.md)) –
the incident is already open. The check then adds the note **Status page
check failed** to that incident instead of opening a second one.

### 3.2 What customers read

The public incident is the same kind as the ones you write under **Tickets ›
Status page** (chapter [Tickets & problem reports](./tickets-and-reports.md)):
one list for customers, in the customer area, on the status page and in the
feeds. Its first text is "We know about it and are working on it. This page
shows when it is fixed."

Your explanation goes on the incident under **Monitor › Incidents** (the
team's view): the card **Status page** shows the component, whether it is
public yet, and the public text. **Post the update** publishes a new line on the
status page and replaces the incident's text in the customer area, in every
language. Your notes on the left stay with your team. What you write, here or
with **Edit** under **Tickets › Status page**, stays until the incident ends:
the panel then only changes the severity, its own title and the channels.

### 3.3 A note for the customers of one network

When only one network does not arrive, the page's components are fine, and its
customers find nothing there. You can tell them: **Write a note** on a finding
or a row under **Monitor › Reach** (chapter [Servers](./servers.md), section 11).

The text is filled in for you in the panel's languages ("Customers of {network}:
we know that playback does not start for some of you at the moment. We are
looking into it."). Change it as you like, one **Language** after the other. Then
choose:

| Field | What it does |
|---|---|
| **Shown to** | **Everybody**, or **Visitors of this network**. Who opens the page over another network, for example a mobile one, does not see the second kind. |
| **Shown until** | At most 30 days ahead. Then the note goes by itself. |

**Publish** puts it on the status page at once, above the incidents. The panel
never publishes one by itself, and a finding that ends does not take it off:
use **Take off the page** under **Notes on the status page**. Notes are not in
the feeds (section 2).

---

## 4. Maintenance

**Monitor › Incidents › Maintenance** lists the windows: scheduled, running and
past ones, with a countdown.

**Schedule maintenance…** opens the form:

| Field | Meaning |
|---|---|
| **Title** | e.g. "Panel update" – customers read it |
| **Text for customers** | optional: what changes and what they may notice |
| **Starts** / **Ends** | in your browser's time; at most 14 days long |
| **Announce** | **At once**, **1 / 3 / 7 day(s) before** or **At a time of my choice**: from then on customers see it |
| **Affected** | **Everything** or the components you tick (**All stream servers** for every server) |
| **Tell the apps** | while it is announced, the **Message to all lines** (Settings › Playlist & API) names it with its times; your old message comes back afterwards, unless someone changed it meanwhile |
| **Reseller panel read only** | "While the maintenance runs, resellers can look at everything but change nothing, in the panel and with API keys." Off: the reseller panel works as always |

Once announced, the window appears

- on the status page, with the countdown to its start,
- as a strip above the pages of the customer area and of the reseller panel
  (and your team's), with **Details** leading to the status page.

At its start it runs by itself: the strip and the page say **Maintenance in
progress** with the time left, its components show **Maintenance**, and their
checks pause – nothing is reported to the team or the public for them. At its
end it is done by itself.

The row's menu: **Edit…**, **Start now** (ahead of time; it keeps its planned
length, so its end moves with it), **Extend…** (by minutes), **End now**
(early), **Cancel maintenance** (only before it began). While it runs you can
still edit everything but its start and the announcement.

**Start maintenance now…** is for urgent work: title, text, length in minutes,
components; it starts at once without an announcement ahead.

With **Reseller panel read only** a running window refuses every change of a
reseller account on the server: in the panel, with API keys and for accounts at
every level ("Maintenance is in progress: nothing can be changed right now.
Please try again later."; the API answers 503 `maintenance_read_only`). Reading,
signing in and out and hiding a notice go on working, and so does a reseller's
own sign-in: setting up two-factor sign-in, its passkeys and **Sign out
other sessions**. The strip tells resellers "During this maintenance you can
look at everything, but changes are not possible." A mass edit a reseller
started before the window stops changing lines when the window begins: its
result lists the lines it no longer changed, each with that message. What
customers do is not held up: their orders and renewals are delivered and
booked as always. Your team is not affected. It ends with the window, at the
latest half a minute after its end.

On the panel's server the same works with `sudo iptvos maintenance` (chapter
[The iptvos command](./server-commands.md)).

---

## 5. Settings › Public status page

| Field | Default | Meaning |
|---|---|---|
| **Public status page** | on | the page at `/status`; off: it says "The status page is not available." The checks and the team's incidents go on. |
| **Check every** | 5 minutes | 1–15 minutes |
| **Public after** | 10 minutes | 5–60 minutes, and at least three failed checks in a row |
| **Stream servers as one row** | off | one row **Playback** for all servers instead of one row per server |

**Components** lists every component with its **Public name** (empty: the
panel's word, shown greyed), its **Place** (lower first), **Shown**, its state,
the last check and – for your team only – why it failed. **Save** stores the
row. A hidden component is still checked and still tells your team.

With **Stream servers as one row** the servers' own rows say "Shown in the
“Playback” row"; without it, the **Playback** row says "Shown as one row per
server".

---

## 6. For scripts and monitoring

- `GET /api/status` (no sign-in): `overall`, `components` (name, state,
  uptime, days), `maintenance`, `open` and `recent` incidents, `checked`,
  `check_minutes`.
- `GET /api/maintenance` (no sign-in): the announced and running windows – the
  strips use it, also while the status page is off.
- `GET /api/status/feed.atom`, `GET /api/status/feed.rss`: the incidents and
  the announced maintenance of the last 30 days.

The team's API: `GET /api/admin/status-page`, `PUT
/api/admin/status-page/components/{key}`, `GET|POST /api/admin/maintenance`,
`PUT /api/admin/maintenance/{id}`, `POST
/api/admin/maintenance/{id}/start|end|cancel|extend`, `POST
/api/admin/status-page/incidents/{id}/updates`.
