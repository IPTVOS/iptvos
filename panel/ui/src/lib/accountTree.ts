// The Resellers list as a tree (#152): every account right under its parent (super reseller →
// reseller → sub-reseller), indented with a tree line. Plain functions (no React), tested in
// scripts/accounttree.test.mjs.
//
// - A search or a role filter keeps the tree: a matching account shows with the accounts above
//   it (they are context, `match: false`), so a sub-reseller is never shown without its parents.
// - A sort orders the accounts among their siblings; the tree stays.
// - Pages are cut between top-level groups: a group (a top-level account with everything below
//   it) is never split, a page takes groups until the next one would pass the page size (a
//   single group larger than a page has a page of its own).

export interface TreeItem { id: number; parent_id?: number | null }

export interface TreeRow<T> {
  item: T;
  /** 0 for a top-level account */
  depth: number;
  /** the account matches the search / filter (false: shown only as the parent of a match) */
  match: boolean;
  /** the last of its siblings (the tree line ends here: └ instead of ├) */
  last: boolean;
  /** per level above it (1 … depth-1): whether that ancestor has siblings after it, i.e. a line runs through */
  rails: boolean[];
}

export interface TreeOptions<T> {
  /** what the search and the filter ask for; none: every account matches */
  match?: (a: T) => boolean;
  /** the order among siblings (the column sort); none: the order of the input */
  compare?: (a: T, b: T) => number;
  /**
   * An account shown at the top even though its parent is in the list (a reseller's own sub-accounts
   * next to its own row). An account whose parent is not in the list is at the top anyway.
   */
  root?: (a: T) => boolean;
  /** top-level accounts that stay first whatever the sort (the signed-in account itself) */
  pinFirst?: (a: T) => boolean;
}

/** The tree as groups of rows: one group per top-level account, in the order of display. */
export function treeGroups<T extends TreeItem>(items: readonly T[], opts: TreeOptions<T> = {}): TreeRow<T>[][] {
  const byId = new Map(items.map((a) => [a.id, a]));
  const isRoot = (a: T) => a.parent_id == null || !byId.has(a.parent_id) || a.parent_id === a.id || !!opts.root?.(a);
  const kids = new Map<number, T[]>();
  const roots: T[] = [];
  for (const a of items) {
    if (isRoot(a)) roots.push(a);
    else kids.set(a.parent_id!, [...(kids.get(a.parent_id!) ?? []), a]);
  }
  const order = (list: T[]) => (opts.compare ? [...list].sort(opts.compare) : list);
  const matches = (a: T) => !opts.match || opts.match(a);

  // shown: it matches, or something below it does (a loop in the data is cut where it closes)
  const shownMemo = new Map<number, boolean>();
  const shown = (a: T, seen: Set<number>): boolean => {
    const known = shownMemo.get(a.id);
    if (known !== undefined) return known;
    if (seen.has(a.id)) return false;
    seen.add(a.id);
    const v = matches(a) || (kids.get(a.id) ?? []).some((c) => shown(c, seen));
    shownMemo.set(a.id, v);
    return v;
  };

  const groups: TreeRow<T>[][] = [];
  const placed = new Set<number>();
  const walk = (a: T, depth: number, last: boolean, rails: boolean[], out: TreeRow<T>[]) => {
    if (placed.has(a.id)) return;
    placed.add(a.id);
    out.push({ item: a, depth, match: matches(a), last, rails });
    const below = order((kids.get(a.id) ?? []).filter((c) => !placed.has(c.id) && shown(c, new Set())));
    // a child's rails: this row's, plus whether a line runs on past this row (it has siblings after it)
    const next = depth === 0 ? [] : [...rails, !last];
    below.forEach((c, i) => walk(c, depth + 1, i === below.length - 1, next, out));
  };
  const top = order(roots.filter((a) => shown(a, new Set())));
  const pinned = opts.pinFirst ? [...top.filter(opts.pinFirst), ...top.filter((a) => !opts.pinFirst!(a))] : top;
  for (const a of pinned) {
    const g: TreeRow<T>[] = [];
    walk(a, 0, true, [], g);
    if (g.length) groups.push(g);
  }
  return groups;
}

export interface TreePage<T> {
  rows: TreeRow<T>[];
  /** 1-based, clamped to the pages there are */
  page: number;
  pages: number;
  /** the rows shown, 1-based, and all rows of the list */
  from: number;
  to: number;
  total: number;
}

/** One page of the groups: whole groups only, up to perPage rows (a larger group alone). */
export function treePage<T>(groups: readonly TreeRow<T>[][], page: number, perPage: number): TreePage<T> {
  const pages: TreeRow<T>[][] = [];
  let cur: TreeRow<T>[] = [];
  for (const g of groups) {
    if (cur.length > 0 && cur.length + g.length > perPage) {
      pages.push(cur);
      cur = [];
    }
    cur = cur.concat(g);
  }
  if (cur.length > 0) pages.push(cur);
  const total = pages.reduce((n, p) => n + p.length, 0);
  const n = Math.max(1, pages.length);
  const at = Math.min(Math.max(1, Math.floor(page) || 1), n);
  const before = pages.slice(0, at - 1).reduce((s, p) => s + p.length, 0);
  const rows = pages[at - 1] ?? [];
  return { rows, page: at, pages: n, from: rows.length ? before + 1 : 0, to: before + rows.length, total };
}
