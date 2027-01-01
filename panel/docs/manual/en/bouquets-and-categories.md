---
description: "Sort channels into categories in IPTV OS, put them together into bouquets and assign them to your customers' lines."
---

# Bouquets & Categories

This chapter explains how to organise your channels in IPTV OS (**categories**),
put them together into line-ups (**bouquets**) and assign them to your customers
(**lines**), with one running example, "Germany".

In the menu you find everything under **Streams › Categories**, **Streams › Bouquets**
and **Streams › Order**, and the lines under **Customers & sales › Lines**.

---

## 1. The terms in one sentence

| Term | What it is | Who sees it? |
|---|---|---|
| **Channel / stream** | A single live channel, e.g. "Sample TV 1 HD". | – |
| **Category** | A group of channels, e.g. "DE \| Sport". This is how channels appear in the player (folder / group). | The viewer, as a folder in the player. |
| **Bouquet** | A line-up of whole categories and/or single channels, e.g. "Germany". Decides **what** a line may watch. | Only you in the panel. The viewer never sees bouquets, only the categories inside them. |
| **Line** | A customer account (username/password, M3U, Xtream API, MAG). | – |
| **Package** | A sales offer (duration, connections, bouquets) that new lines are created from. | – |

The short version:

> **Categories organise. Bouquets grant access. Lines get bouquets.**

Good to know:

- Categories and bouquets are **independent** of each other. A category can be in
  any number of bouquets, or in none.
- A channel can be in **several categories** at once (e.g. "DE | Sport" and
  "DE | HD"). It then appears in the player in each of these categories.
- There are three kinds of categories: **Live**, **Movie (VOD)** and **Series**.
  The kind is set when you create the category and cannot be changed later.

---

## 2. The example: bouquet "Germany" with 5 categories

We build this offer:

```
Bouquet "Germany"
├── DE | General      (Sample TV 1, Sample TV 2, Sample TV 3 …)
├── DE | News         (Sample News 24, Sample Info …)
├── DE | Sport        (Sample Sport 1, Sample Sport 2 …)
├── DE | Kids         (Sample Kids, Sample Toons …)
└── DE | Documentary  (Sample Docs, Sample Knowledge …)
```

### Step 1 – Create the categories

1. Open **Streams › Categories**, tab **Live**.
2. Create the five categories: `DE | General`, `DE | News`, `DE | Sport`,
   `DE | Kids`, `DE | Documentary`.
3. Drag the rows into the order in which they should appear in the player.

> **Tip:** The part before the `|` (here `DE`) groups the categories in the
> bouquet selection. With many countries you quickly find all `DE |` categories.

> **Content language (movies and series):** a movie or series category has a
> **Content language**: posters, titles and descriptions of its titles come
> from TMDB in it (`DE | Movies` → Deutsch, `TR Filmler` → Türkçe). A new
> category takes it from the language tag at the start of its name, else from
> **Settings › Default content language**; **The library's language** uses the
> library's. Change it with **Rename**; the titles are then fetched again.

### Step 2 – Put the channels into the categories

Assign every channel under **Streams › Live Streams** to one or more categories,
either one by one in the channel dialog or for many channels at once: select the
channels, choose **Categories** in the bar, mode **Add**.

When you import an M3U, IPTV OS already suggests categories and bouquets based on
the groups of the source.

### Step 3 – Create the bouquet

1. Open **Streams › Bouquets** and click **New bouquet**.
2. **Name:** `Germany`.
3. Under **Categories**, tick the five `DE |` categories.
4. Optionally add extra channels from other categories under **Single channels**
   (e.g. a single Austrian channel).
5. Optionally add movie or series libraries under **Libraries**.
6. Optionally choose a **Content language**: "Lines with this bouquet get films
   and series in this language first when a title is there in several. A line's
   own content language goes before it." **None** is the default (chapter
   [Library](./library.md), section 5.5).
7. Save.

Because you put **whole categories** into the bouquet, every channel in these
categories automatically belongs to it, **including channels you add later**. So
you don't have to touch the bouquet when a new sports channel comes along: put it
into `DE | Sport` and you're done.

### Step 4 – Give the bouquet to a line

1. **Customers & sales › Lines**, open a line (**Edit line**) or **New line**.
2. In the **Bouquets** section, tick the bouquet `Germany`.
3. Save.

The customer now sees exactly the five categories and their channels in the player.

---

### All at once: templates

**Templates** at the top of both pages creates many categories and bouquets in
one go.

1. Under **Template** choose a ready-made one (**Live channels** or **Movies and
   series**) or one of your own. For the ready-made ones you choose the
   **Language of the names**.
2. **In front of every name** is for a prefix, e.g. `DE | `.
3. The list shows what the template makes. Untick what you do not want. Entries
   marked **Exists** are already there and stay as they are.
4. Click **Create**. New bouquets hold their categories right away, also those
   that were there before. Then put the channels into the categories (step 2).

**Save your categories and bouquets as a template** keeps the names, the order
and which categories a bouquet holds, without channels, movies and a library's
automatic categories. Delete one of your own with **Delete**; categories and
bouquets made from it stay.

## 3. What exactly does a line see?

| The line has … | It sees … |
|---|---|
| **no bouquet** | **every** active channel, movie and series (exception: adult libraries, which are only available through a bouquet). |
| **one or more bouquets** | only the channels, movies and series **from these bouquets**, added together. |

The panel shows this right in the line form:
"No bouquet selected: the line sees every channel, movie and series." or
"The line sees only the channels, movies and series of the {n} selected bouquets."

More rules:

- **Empty categories are hidden.** If a line has no visible channel in a
  category, that category doesn't appear for it.
- **Disabled channels** are seen by nobody.
- **Channels in several categories** appear for the line in *each* of their
  categories as soon as the channel is granted to it, even in a category that
  is not in the bouquet itself. So only put a channel into several categories if
  it really should appear in all of them.
- **Channels without a category** end up under "Uncategorized" at the end of the list.
- **Adult categories (18+)**: depending on the line's setting they are shown
  normally, locked behind a PIN, or not delivered at all.

---

## 4. New bouquets and existing lines

This is the most important point in practice:

> **A new bouquet reaches lines through their packages.**
> Tick **Add to all packages** in **New bouquet**: every package then includes
> it, and every line on those packages gets it too. Without the tick it is in
> no package and on no line until you assign it; the panel reminds you:
> "Bouquet created; assign it to lines or packages."

What this means for your existing lines:

| Line | After you create the new bouquet without the tick |
|---|---|
| already has bouquets (e.g. only "Germany") | does **not** see the new bouquet until you assign it. |
| has no bouquet at all | already sees everything anyway, so also the content of the new bouquet. |

### Example: unlock bouquet "Austria" for all Germany customers

You have 300 lines with `Germany` and now create `Austria`
(`AT | General`, `AT | Sport`). This is how you give it to all of them at once:

1. **Customers & sales › Lines** (or **Mass Edit › Lines**).
2. Select the lines, e.g. find all affected lines with search/filter, then
   select all.
3. Click **Bouquets** in the bar.
4. Choose the mode:
   - **Add**: `Austria` is added, the existing bouquets stay.
     **This is the right one here.**
   - **Remove**: the chosen bouquet is removed from the lines.
   - **Replace**: the lines get *exactly* the chosen bouquets, all others are
     removed ("Replace: the selection gets exactly these entries, all others are
     removed.").
5. Tick `Austria` and click **Apply to {n}**.

Very large selections are processed in the background as a job.

### New channels in an existing bouquet

- Put the channel into a category that is in the bouquet: every line with the
  bouquet sees it automatically.
- Put the channel into the bouquet on its own (**Single channels**): same result.

The change takes effect in the panel after about one minute at the most. The
customers' apps show it **the next time they refresh the channel list**. Depending
on the app, that happens on restart or via the app's own "refresh playlist" option.

---

## 5. Packages and bouquets

In a **package** (**Customers & sales › Packages**) you decide which bouquets a
new line gets. Without a bouquet in the package: "No bouquet selected: lines get
every channel."

This is how it behaves:

| Action | Effect on the line's bouquets |
|---|---|
| **New line with a package** (in the panel, in the shop, trial) | The package's bouquets are **copied** into the line. As an admin you can still adjust them in the form. |
| **Extend a line with a package** | The line's bouquets are **replaced** by those of the package (if the package has bouquets). |
| **Extend a line by days** | Bouquets stay unchanged. |
| **Change a package's bouquets later** | The package's lines **follow**: a bouquet added is given to them, one removed is taken from them. Bouquets a single line was given on top stay; a line without bouquets keeps seeing every channel. |

> **In practice:** Lines without a package, or lines you want to treat
> differently from their package, are still changed with a mass edit
> (**Bouquets › Add**, see section 4).

**Resellers** only choose the package when they create a line. The bouquets come
from the package. They can untick some of them for a line and tick them again, but
never add one the package does not have (chapter [Lines](./lines.md), section 9).

---

## 6. Order in the player

You control the order of categories and channels in the player under
**Streams › Order**:

1. **Bouquets**: The categories of a bouquet higher up appear first. If `Germany`
   is above `Austria`, all `DE |` categories come before the `AT |` categories.
2. **Categories**: order within a bouquet (same order as under
   **Streams › Categories**).
3. **Channels of a category**: order of the channels within a category.
   With **First channel number** a category can start at a fixed number
   (e.g. sport from 100).

The categories of library movies and series are the exception: the player lists
them in the order of **Streams › Categories**, whatever their bouquet.

In addition, every line can have its **own bouquet order** (in the line under
**Bouquet order of this line**, or set by the customer in the customer area).
**Back to the default** removes it again. When you save the global bouquet order,
**Also replace the lines' own orders** resets all of the lines' own orders.

---

## 7. Deleting – what happens?

**Deleting a bouquet**

- Lines and packages that still have other bouquets only lose this one.
- If it is the **only** bouquet of a line or a package, the panel **refuses** to
  delete it. Otherwise those lines would suddenly see *every* channel.
  Assign them a different bouquet first.

**Deleting a category**

- The channels are kept, but end up without a category.
- **Watch out:** The category also disappears from every bouquet. Lines then no
  longer see its channels, unless a channel is still in the bouquet through
  another category or as a single channel. Move the channels to another category
  before you delete it.
- Library categories that were created automatically cannot be deleted.

**Unticking a line's last bouquet**

- This is allowed (in the form, or with a mass edit **Remove** / **Replace** with
  an empty selection). The line then sees **every** channel.
  Check this before you remove bouquets in bulk.

---

## 8. Frequently asked questions

**I created a new bouquet, but my customers don't see it.**
It isn't assigned to any line yet. See section 4: select the lines,
**Bouquets › Add**.

**A customer suddenly sees every channel.**
The line no longer has a bouquet. Assign one again.

**I changed the package, but existing customers don't see anything new.**
A package's bouquets reach its existing lines by themselves (not a line without
bouquets: it sees everything anyway). Its connections and duration apply to new
lines and to extensions with the package; adjust existing lines with a mass
edit.

**A category is missing for a customer.**
Either it isn't in any of their bouquets, or it has no visible (active) channel
for them. Empty categories are hidden.

**A channel shows up in a category that isn't in the bouquet at all.**
The channel is in several categories. It appears in all of them as soon as it is
granted through one category. Remove it from the unwanted category.

**The order is wrong for a customer.**
Check whether the line has its own bouquet order, and have the customer refresh
the channel list in their app.
