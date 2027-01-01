# IPTV OS 2.0 design language

The source of truth for how the panel looks and behaves: the admin and reseller panel, the customer area and the
CMS (`panel/ui`). Issue #156. The tokens live in `panel/ui/src/styles.css`, the components in
`panel/ui/src/components/ui`, the data-viz helpers in `panel/ui/src/lib/viz.ts` (tested in
`panel/ui/scripts/viz.test.mjs`). The working rules for building a page are in the `ui` skill
(`.claude/skills/ui/SKILL.md`); where the two disagree, this file wins.

The pilot is the **Servers** list and the server page's header (`pages/EngineServersPage.tsx`,
`pages/ServerVitals.tsx`, `pages/EngineServerPage.tsx`). New and reworked pages follow it.

## 1. What it is built on

The panel is an operator's console: it is scanned and operated, not read top to bottom. We looked at how the
data-dense consoles of 2024–2026 do it and kept what fits a self-hosted IPTV panel:

- **Vercel Geist**: colour scales with fixed roles per step (backgrounds, borders, solid, text), a type scale named
  by role and size, tabular figures for numbers. Its gauge uses the product's own thresholds ("≥80 % warning,
  ≥95 % error; don't invent gauge-only thresholds") and never encodes a threshold by colour without text.
  ([colors](https://vercel.com/geist/colors), [typography](https://vercel.com/geist/typography),
  [gauge](https://vercel.com/geist/gauge))
- **GitHub Primer DataTable**: three cell paddings (condensed, normal, spacious), numbers right-aligned in tabular
  figures, the actions column without a visible header, skeletons shaped like the real rows, "start with 20 rows
  per page", explicit column widths because `auto` widths shift when content changes.
  ([guidelines](https://primer.style/product/components/data-table/guidelines))
- **Radix Colors / shadcn**: a 12-step scale where each step has one job (app background, subtle background,
  component states, borders, solid, low- and high-contrast text); dark mode is its own scale, not an inversion.
  ([scale](https://www.radix-ui.com/colors/docs/palette-composition/understanding-the-scale))
- **Linear's 2024 redesign**: less chrome and accent, more hierarchy and density in navigation, colour generated in a
  perceptual space, text darkened in light mode and lightened in dark mode.
  ([article](https://linear.app/now/how-we-redesigned-the-linear-ui))
- **Grafana**: thresholds as one list of breakpoints per metric, shown as colour of the value.
  ([thresholds](https://grafana.com/docs/grafana/latest/panels-visualizations/configure-thresholds/))
- **WCAG 2.2**: 4.5:1 for text, 3:1 for the parts of a graphic needed to read it (1.4.11) unless the same value is
  printed as text, and a way to pause content that updates by itself (2.2.2).
  ([1.4.11](https://www.w3.org/WAI/WCAG22/Understanding/non-text-contrast.html),
  [2.2.2](https://www.w3.org/WAI/WCAG22/Understanding/pause-stop-hide.html),
  [meter role](https://developer.mozilla.org/en-US/docs/Web/Accessibility/ARIA/Reference/Roles/meter_role))

The cloud consoles (Cloudflare, Hetzner, DigitalOcean) were not studied in depth: their server lists need a login.

## 2. Principles

1. **Summary before detail.** A list starts with what the operator asks first (how many servers are online, how
   many viewers, how much is sent, does anything need me), then the rows.
2. **One figure, one component.** The same figure looks the same everywhere: viewers of their maximum is always a
   `MetricCell` with a `CapacityBar`, CPU is always a `RingGauge`, on the list, its phone cards and the server page.
3. **Numbers are text.** Every mark (ring, bar, line, dot) has its figure beside it in a text colour. Colour adds
   the level; it never carries the value or the state alone (a state dot has its word as hover text and
   accessible name; a level has its figure in bold).
4. **Calm until it matters.** The accent colour marks a normal share; amber and red are reserved for the warn and
   crit thresholds, which are the same numbers everywhere (section 5). No colour or shadow for decoration.
5. **Same sizes, one spacing scale** (the owner's rule of 13 Dec 2026). Every control is one height; emphasis is by
   weight (`font-medium`, `font-semibold`), never by size; cards in a row are equal in height and start on one line.
6. **Stable under live data.** A live page never jumps: fixed column widths, tabular figures, no re-sort on refresh,
   a changed figure fades in once. The page says how old its figures are and can be paused.
7. **Dense, not cramped.** Comfortable rows by default, compact rows on request; what compact drops is context
   (second lines, bars), never the figure.
8. **Both themes are designed.** Dark values are their own steps, validated on the dark surfaces, not an inversion.
9. **Motion means change.** Only a value moving to its new figure or a panel opening moves; nothing loops except
   the "live" pulse, and nothing moves with `prefers-reduced-motion`.

## 3. Tokens

### 3.1 Type

Inter (variable) for everything, `ui-monospace` for versions, keys and paths. Body text is 14 px / 1.45.

| Step | Size / line | Class | Use |
|---|---|---|---|
| micro | 11 / 14 | `text-2xs` | Tooltips of a mark, labels inside a ring (`md`), tile labels in caps (StatCard) |
| small | 12 / 16 | `text-xs` | Second lines of a cell, field hints, table headers |
| ui | 13 / 18 | `text-ui` | Dense table text, chips, pagers, the figure beside a small ring |
| body | 14 / 20 | `text-sm` | Default text, table cells, controls |
| large | 16 / 24 | `text-base` | Rarely: a lead sentence |
| title | 20 / 28 | `text-xl` | A record's name (EntityHeader) |
| page | 24 / 32 | `text-2xl` | The page title and a tile's figure; nothing else |

Weights: 400 text, 500 (`font-medium`) for a cell's figure and names, 600 (`font-semibold`) for titles and for a
figure at or above its warn level. Numbers that line up (table cells, axes, pagers) use `tabular` /
`tabular-nums`; a single large figure (a tile) keeps proportional figures.

### 3.2 Spacing and sizes

One 4 px grid, Tailwind's steps: 4 (`1`), 6 (`1.5`), 8 (`2`), 12 (`3`), 16 (`4`), 20 (`5`), 24 (`6`), 32 (`8`).

| What | Value |
|---|---|
| Page rhythm (between cards, header and content) | `space-y-5` (20) |
| Card padding; a table's outer columns | `p-5` / `pl-5`, `pr-5` (20) |
| Between fields, tiles, grid items | `gap-4` (16) |
| Inside a cell: figure → bar → second line | `gap-1` (4) |
| Control height (inputs, selects, buttons, segmented, toolbar) | 36 px (`h-9`); `icon-sm` buttons in rows 32 px |
| Table header row | 40 px comfortable, 36 px compact |
| Status dot | 10 px, with a 2 px ring in the surface colour |
| Ring gauge | 28 px (`sm`: tables, cards, the server page's tiles), 40 px (`md`), 64 px (`lg`) |
| Capacity bar | 4 px (`sm`), 6 px (`md`) |
| Sparkline | 96 × 28 px in a table, 200 × 28 px in a phone card |

### 3.3 Radius and elevation

| Token | Value | Use |
|---|---|---|
| `rounded-md` | 6 px | Controls, chips, tiles inside a card |
| `rounded-lg` | 8 px | Cards, menus, dialogs |
| `rounded-full` | – | Pills (badges), dots, the ends of bars and ring strokes |
| e0 | flat | The page (`--bg`) |
| e1 | `--card-shadow` | Cards in the staff skin; none in dark mode (the border separates) |
| e2 | `--shadow-pop` | Menus, popovers, a sparkline's tooltip |

### 3.4 Colour

Components use only the semantic tokens (`bg-surface`, `text-muted`, `bg-viz-fill`, …), never raw colours. Light and
dark values are in `:root` and `[data-theme='dark']` of `styles.css`.

| Role | Tokens | Light | Dark | Target |
|---|---|---|---|---|
| Page, card, hovered row, chip | `bg`, `surface`, `surface-2`, `surface-3` | #f4f5f7, #fff, #f7f8fa, #eef0f3 | #0e0f11, #17181b, #1d1f23, #25282d | – |
| Lines | `border`, `border-strong` | #e2e5e9, #cfd4da | #2a2d33, #3a3e46 | – |
| Text | `text`, `text-2`, `muted` | #1b1d21, #464b54, #656b78 | #eceef1, #b6bbc4, #8b919b | 4.5:1 on every surface |
| Accent | `primary` (+ `-hover`, `-soft`, `-fg`) | #2563eb | #5b9dff | 4.5:1 as text |
| Status | `success`, `warning`, `danger` (+ `-soft`) | #0b7a37, #935b00, #c3261b | #3fbf6b, #e0a63a, #ff6b61 | 4.5:1 as text and on their soft tint |
| Data: a share | `viz-fill` | #2563eb | #5b9dff | 3:1 on card, hovered row, chip |
| Data: warn level | `viz-warn` | #b87100 | #e0a63a | 3:1 |
| Data: crit level | `viz-crit` | #dc2626 | #ff6b61 | 3:1 |
| Data: sending ↑ | `viz-up` | #2a78d6 | #4b95f0 | 3:1 |
| Data: receiving ↓ | `viz-down` | #14885d | #2fbf86 | 3:1 |
| Data: not measured | `viz-none` | #cfd4da | #3a3e46 | – (always with "–") |

A mark's track is the mark's own colour at `--viz-track-alpha` (16 % light, 20 % dark), so the level reads across
the whole ring or bar. Text never takes a data colour; the figure beside a mark is `text`, `text-2` or `muted`.
`node panel/scripts/check-contrast.mjs` checks every pair above (text 4.5:1, marks 3:1) and runs in CI.

### 3.5 Motion

| Token | Value | Use |
|---|---|---|
| `--dur-fast` | 120 ms | Hover, press, focus |
| `--dur-base` | 200 ms | A menu or drawer opening, a state change |
| `--dur-slow` | 400 ms | A ring or bar moving to its new value, a changed figure fading in (`animate-value`) |
| `--ease-ui` | cubic-bezier(0.22, 1, 0.36, 1) | Everything that moves |

All of it is off with `prefers-reduced-motion` (`motion-safe:` classes, and the `@media` blocks in `styles.css`).

### 3.6 Density

| | Comfortable (default) | Compact |
|---|---|---|
| Row | about 72 px with a bar (figure, bar, context), 56 px without | about 48 px (name and host, one line of figures) |
| Cell padding | 12 px (`cellPadding="tight"`) or 16 px | 8 px |
| Text | 14 px | 13 px |
| Kept | figure, bar, second line | figure (viewers as "54 / 200"), chip, ring |

The choice is per viewer, kept in the browser (`localStorage`); the page works without it.

## 4. Data-viz primitives

All but `LivePicture` in `components/ui`, exported from `components/ui/index.ts`. Their pure helpers are in `lib/viz.ts`.

| Component | What it shows | Accessible as |
|---|---|---|
| `StatusDot` | A state: `ok`, `warn`, `crit`, `off`, `info`. As a badge with its word, or `bare` (10 px dot) in a row's first column; `pulse` for live. | `role="img"` with the word as name and hover text |
| `RingGauge` | A share 0–100 as a ring from twelve o'clock, coloured by level, figure beside it (`sm`: the list and the server page's tiles) or inside (`lg`). `null` draws a grey ring with "–"; pages show a plain "–" where nothing was measured. | `role="meter"`, name = what it measures, value text = percent and detail |
| `CapacityBar` | How much of a maximum is used, a thin rounded bar on its own colour's track; nothing without a maximum. | `role="meter"` |
| `UpDownChip` | ↑ sending and ↓ receiving in one chip, compact rates ("174 M"); arrows carry `viz-up` / `viz-down`. | `role="img"`, "Sending 174 Mbit/s · Receiving 4.6 Mbit/s" |
| `Sparkline` | One series over a short window: 1.5 px line, 10 % wash, the newest point as a dot ringed in the surface colour; no axes; a gap breaks the line; hover (pointer) shows the minute's value and age. | `role="img"` with a summary ("Viewers in the last hour: now 54, peak 61") |
| `MetricCell` | A figure (medium; semibold from warn), an optional mark, a muted second line; fades in when the figure changes. | its text |
| `StatCard` | A summary tile: caps label, a figure, one sentence. Tiles in a row are one height. | its text |
| `LivePicture` (`components/LivePicture`) | A running channel's still picture in a 16:9 box of fixed size (48 px wide in the list, 64 px on a phone's card, the card's width in the editor) with its age beside or below it in muted text. Without a picture the box stays, with a grey screen icon. The list's column steps back where the table has no room for it (`useRoomForPictures`), so it never pushes another one out; the picture then stands in the logo's place (`LivePictureLogo`). | the picture or icon with "Live picture, 12 sec. ago" or "No live picture" as name and hover text |
| `ShareBar` | A part of a whole (a channel's share of the viewers) as a thin accent bar, no thresholds; the figure stays beside it. | `role="meter"`, name = what it is a share of |

Rules for marks (from the `dataviz` skill): thin marks, round ends, a 2 px surface ring around a dot that sits on a
line, no gridlines or axes in a sparkline, a single series needs no legend (the column or tile names it), status
colours never used for a series.

## 5. Thresholds

One list, used by every mark and by "Needs attention". Defined in `lib/viz.ts` (`USAGE`, `PING`):

| Metric | Warn from | Crit from |
|---|---|---|
| CPU, RAM, disk, network card use, viewers of their maximum | 80 % | 95 % |
| Ping (the panel's control stream round trip) | 150 ms | 400 ms |

A server "needs attention" when it is online and a metric is at warn or above, its ping is slow, its agent is behind
the panel, or it is draining, and, online or not, when it has an error of its own (#183: an update needed or
failed, a certificate, a full disk, relays, its play port; "away" is its state, not a mark).

## 6. Tables

- **One `DataTable`.** Sticky header (`stickyHeader`), the actions column last (`actionsColumn`, sticky on the right,
  no visible header).
- **Views and columns.** At the end of a list's toolbar: **Views** (`components/SavedViews`) where the filters are in
  the address, then **Columns** (`ColumnsMenu` with `useHiddenColumns`) where there are more columns than everybody needs.
- **Fixed widths.** The table uses a fixed layout (`fixed`) and every column has a `width`; text that can grow (name,
  host) truncates and shows in full on hover. So neither a live value nor a search or filter moves a column.
- **Figures.** A single number (ping, channels, uptime) is right-aligned in tabular figures; a metric with a mark
  (`MetricCell` with a bar, a ring) is left-aligned so its mark starts on one line.
- **Row hover actions.** The menu (`…`) is always visible (touch, keyboard); the most used action (open the server's
  settings) appears as an icon button on hover and on keyboard focus, from 1024 px.
- **Inline metrics.** Rings, bars, chips and sparklines sit in the cell with their figure; the cell's second line
  gives the context ("of 200", "17 % · 1 Gbit/s").
- **Order.** Where the order is the operator's (servers), a grip in front of every row drags it; the row's menu
  has **Move to top / up / down / to bottom** as the keyboard and touch way. Dragging pauses while a column sorts or
  a search or filter narrows the list (the grips stay, dimmed, with the reason on hover, so no column moves). The
  order is saved at once and shown before the answer arrives; a new server is added last.
- **Live update without a jump.** Rows keep their order on refresh (the order is the operator's or an explicit
  sort), the row component is memoised, figures fade in once, nothing resizes.
- **Toolbar.** Search left (it matches name, host, address and country code), a status filter with counts (All,
  Online, Needs attention, Not connected), then on the right the density switch (two icons) and the live control
  (dot, "Live · updated 4 s ago", a pause button).
- **Why a row needs attention.** An amber warning mark after the name (red when one of its errors is critical); its
  reasons on hover and as its accessible name ("Needs attention: CPU, Disk /srv 97 % full"). The server page lists
  the errors with since when, what was said and the next step (`pages/ServerIssues.tsx`).
- **Pages.** 10 rows by default, 10 / 25 / 50 per page in the pager; the pager hides while everything fits.
- **Phone (below 640 px).** Every row becomes a card: state dot and name with its menu, then labelled figures in two
  columns and the sparkline; a row that has no figures (not connected) says its state in one line. "Show 10 more"
  instead of pages; the filter is a select.

## 7. States

| State | How it looks |
|---|---|
| Loading | Skeleton rows shaped like the real ones (`DataTable` does it); tiles show a skeleton figure. |
| Empty | `EmptyState`: what is missing and what will appear here, with the action that adds the first one. `DataTable` draws a plain-text `empty` as an `EmptyState`; no page writes its own "No … yet" paragraph for an empty list. |
| No match | `EmptyState` "No server matches" with **Clear search and filter**. |
| Error | `Alert tone="danger"` above the table with what went wrong; the last figures stay. |
| Stale | The live control turns amber: "no update for 23 s". |
| Not measured | "–" in `muted`. A row that is not connected says its state on its second line ("Waiting for enrollment", "Away" in red); ping and the sparkline give the reason on hover (an older agent, no figures yet). No empty rings or bars. |
| Not connected row | Its dot is red (away), blue (waiting) or grey (cancelled), its figures are "–", its second line names the state; it stays in its place. |

## 7a. The shell's bottom dock

The footer is one line (40 px) fixed at the bottom of the window, right of the menu. A page's bar sits directly
above it in the same dock: `FormBar` (a form's Save, Discard, Cancel) and `PageBar` (any other bar) are drawn there,
as wide as the content column and lined up with its content, whatever the page. The dock's height is `--bb-h`: the
page's content, toasts, the bulk bar and docked sheets end above it. `FormBar autoHide` shows only while something
is unsaved (Settings, whose sections also save on their own). A page never draws its own floating save bar.
The top dock is its counterpart: the app header and, under it, a page's `PageTopBar` (an edit page's name,
actions and section jumps), sticky together and as wide as the content column. Its height is `--th-h`: sticky
table heads and the settings menu stop under it. The menu's foot (what is new, status page, own account) shows
only in the phone's drawer; on wider screens the footer and the header's account menu carry them.

## 8. Building a page in this language

1. Summary first if the page is a list of things that run (tiles, one row, one height).
2. Use the primitives for every figure; if a figure needs a new mark, add it to `components/ui` with its helper in
   `lib/viz.ts` and a node test, and add it to this file.
3. Thresholds from `lib/viz.ts`; never a local number.
4. Give every column a width; keep live rows in place.
5. Look at 1440, 1920 and 390 px, light and dark, loading, empty and with long names before asking for a merge.
6. `npm test`, `npx tsc -b --noEmit`, `node scripts/check-i18n.mjs`, `node scripts/check-contrast.mjs`.

## 9. The pilot: Servers

XUI's server list (order, status, name with host, IP, connections "n of max", network up/down with link capacity,
CPU and memory rings, ping, version, actions; 10 per page with a search) was the reference for **what** to show.
Every one of its figures is here, plus the role, the address's country, channels, uptime and the last hour, in the
order an operator scans them; the agent's version, channels and uptime need 1536 px (below that an older agent shows
as the row's attention mark, and the server page has all of them). The server page's header shows the same figures
as six tiles of one height. Ping is the
round trip of the panel's control stream to the server (link protocol 19, `internal/engine/uplink`); an older
agent shows "–".
