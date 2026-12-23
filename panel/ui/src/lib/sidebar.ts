// The side menu's rules without React or the DOM (scripts/sidebar.test.mjs): how wide it may be,
// what the browser remembers of it, which entry a page belongs to, which sub-menus are open and
// where the keys move the focus. The two shells (the vendor's AdminShell, the panel's AppShell)
// and components/ui/Sidebar.tsx build on these.

/** The menu's width by hand: between these, in px (the article's 240–300 with a little room). */
export const SIDEBAR_MIN = 240;
export const SIDEBAR_MAX = 320;
/** The icon rail. */
export const SIDEBAR_RAIL = 64;
/** One arrow key on the resize handle. */
export const SIDEBAR_STEP = 16;

/** A width inside the limits; anything that is not a number is the default. */
export function clampWidth(px: unknown, fallback: number): number {
  const n = typeof px === 'number' ? px : typeof px === 'string' && px.trim() !== '' ? Number(px) : NaN;
  if (!Number.isFinite(n)) return fallback;
  return Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, Math.round(n)));
}

/** The width while the edge is dragged: where it started plus the way the pointer went. */
export const dragWidth = (startWidth: number, startX: number, x: number) => clampWidth(startWidth + (x - startX), startWidth);

/** The resize handle's keys: arrows a step, Home the narrowest, End the widest, Enter the default (null: not ours). */
export function resizeKey(key: string, width: number, fallback: number): number | null {
  switch (key) {
    case 'ArrowLeft': return clampWidth(width - SIDEBAR_STEP, fallback);
    case 'ArrowRight': return clampWidth(width + SIDEBAR_STEP, fallback);
    case 'Home': return SIDEBAR_MIN;
    case 'End': return SIDEBAR_MAX;
    case 'Enter': return fallback;
    default: return null;
  }
}

// ---- what the browser remembers (localStorage: a convenience, never needed) ----------------

export interface Stored<T> { read: (v: string | null) => T; show: (v: T) => string | null }

/** '1' or nothing. */
export const storedFlag: Stored<boolean> = { read: (v) => v === '1', show: (v) => (v ? '1' : null) };

/** A list of names as JSON; an empty list is not stored, a broken value is an empty list. */
export const storedList: Stored<string[]> = {
  read: (v) => { try { const l: unknown = JSON.parse(v ?? '[]'); return Array.isArray(l) ? l.filter((x): x is string => typeof x === 'string') : []; } catch { return []; } },
  show: (v) => (v.length ? JSON.stringify(v) : null),
};

/** The width; the default is not stored (a later default applies to everyone who never dragged). */
export const storedWidth = (fallback: number): Stored<number> => ({
  read: (v) => clampWidth(v, fallback),
  show: (v) => (clampWidth(v, fallback) === fallback ? null : String(clampWidth(v, fallback))),
});

/** The list with the name added, or without it when it was in. */
export const toggleIn = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);

// ---- which entry a page belongs to ---------------------------------------------------------

/**
 * How closely a page is under a menu path: the path's length when the page is that path or
 * below it, else 0. An exact path (an overview with sub-pages that are entries of their own)
 * takes only itself.
 */
export function pathLen(pathname: string, path: string, exact = false): number {
  if (pathname === path || pathname === path + '/') return path.length;
  return !exact && pathname.startsWith(path.endsWith('/') ? path : path + '/') ? path.length : 0;
}

/** The entry the page belongs to: the one with the longest matching path (the first of equals); null when none. */
export function bestEntry<T>(entries: Iterable<T>, pathname: string, pathsOf: (e: T) => string[], isExact: (path: string) => boolean = () => false): T | null {
  let best: T | null = null, len = 0;
  for (const e of entries) {
    for (const p of pathsOf(e)) {
      const n = pathLen(pathname, p, isExact(p));
      if (n > len) { best = e; len = n; }
    }
  }
  return best;
}

// ---- which sub-menus and sections are open -------------------------------------------------

/**
 * Whether a sub-menu or a section shows its entries.
 *  - `here`: the page is one of its entries – then it is open, unless it was folded by hand
 *    while on that page (`foldedHere`, forgotten with the next page);
 *  - else what the browser remembers: `toggled` turns the default (`openByDefault`) around.
 */
export function groupOpen(o: { here: boolean; foldedHere?: boolean; openByDefault?: boolean; toggled: boolean }): boolean {
  if (o.here) return !o.foldedHere;
  return o.openByDefault ? !o.toggled : o.toggled;
}

// ---- the keys ------------------------------------------------------------------------------

/** Arrow keys, Home and End in the menu: the index of the entry the focus moves to (null: not ours; no wrap-around). */
export function navStep(key: string, index: number, count: number): number | null {
  if (count <= 0) return null;
  switch (key) {
    case 'ArrowDown': return Math.min(count - 1, index + 1);
    case 'ArrowUp': return Math.max(0, index < 0 ? 0 : index - 1);
    case 'Home': return 0;
    case 'End': return count - 1;
    default: return null;
  }
}

/** Tab in the phone's drawer: the focus stays inside – past the last comes the first (null: the browser's own step). */
export function trapStep(index: number, count: number, shift: boolean): number | null {
  if (count <= 0) return null;
  if (index < 0) return shift ? count - 1 : 0;
  if (!shift && index === count - 1) return 0;
  if (shift && index === 0) return count - 1;
  return null;
}
