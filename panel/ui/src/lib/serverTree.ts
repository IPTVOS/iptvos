// A channel's servers as a tree (#146, K-228): the editor's Servers card and Mass Edit › Servers.
//
// The tree is only a view of the engine's model (internal/engine/seed): an ordered list of servers, each with
// an optional parent pin, and the source mode.
//   - one source server (single): the first server of the list is the root, the source server. A server
//     without a pin pulls from it (level 2); a pinned server sits under its parent. The tree goes at most 4
//     levels deep, the source server included (seed.Params.MaxDepth). The list is the tree read from top to
//     bottom: when the source server is offline, the next server takes over the source.
//   - several source servers (multi): every server pulls the provider itself, so every server is a root and
//     there is no nesting (the engine ignores parent pins in multi mode; they stay in the list unchanged, so
//     switching back brings the tree back).
// Pure functions without React: scripts/servertree.test.mjs checks them.

export type SourceMode = 'single' | 'multi';
export interface TreeRow { id: number; parent: number }
/** One line of the tree as it is drawn: depth 1 is a root. */
export interface TreeNode {
  id: number;
  /** the server it pulls from; 0 for a root */
  parent: number;
  depth: number;
  /** its place among its siblings (the servers with the same parent) and their number */
  index: number; siblings: number;
}
export type DropPlace = 'before' | 'after' | 'inside';

export const MAX_DEPTH = 4;

/** The list in tree order (each server followed by the servers below it) with only pins the engine can use:
 *  in single mode a pin to the source server, to itself, to a server not in the list, one that closes a loop
 *  or one that would go deeper than 4 levels becomes "pulls from the source server", which is what the engine
 *  does with such a pin anyway. Multi mode keeps the list as it is. */
export function normaliseTree<T extends TreeRow>(rows: T[], mode: SourceMode): T[] {
  if (mode === 'multi' || rows.length === 0) return rows;
  const root = rows[0].id;
  const byId = new Map(rows.map((r) => [r.id, r]));
  const parent = new Map<number, number>();
  for (const r of rows) parent.set(r.id, r.id === root || r.parent === root || r.parent === r.id || !byId.has(r.parent) ? 0 : r.parent);
  for (const r of rows) { // loops: a server that meets itself going up pulls from the source server
    const seen = new Set<number>([r.id]);
    for (let p = parent.get(r.id)!; p !== 0; p = parent.get(p)!) {
      if (seen.has(p)) { parent.set(r.id, 0); break; }
      seen.add(p);
    }
  }
  const depth = new Map<number, number>([[root, 1]]);
  const depthOf = (id: number): number => {
    const known = depth.get(id);
    if (known !== undefined) return known;
    const p = parent.get(id)!;
    let d = p === 0 ? 2 : depthOf(p) + 1;
    if (d > MAX_DEPTH) { parent.set(id, 0); d = 2; } // too deep
    depth.set(id, d);
    return d;
  };
  rows.forEach((r) => depthOf(r.id));
  const children = new Map<number, number[]>(); // in list order
  for (const r of rows.slice(1)) {
    const p = parent.get(r.id)!;
    children.set(p, [...(children.get(p) ?? []), r.id]);
  }
  const out: T[] = [{ ...rows[0], parent: 0 }];
  const walk = (p: number) => {
    for (const id of children.get(p) ?? []) {
      out.push({ ...byId.get(id)!, parent: parent.get(id)! });
      walk(id);
    }
  };
  walk(0);
  return out;
}

/** The tree as drawn, top to bottom (the list must be normalised). */
export function flattenTree(rows: TreeRow[], mode: SourceMode): TreeNode[] {
  if (rows.length === 0) return [];
  if (mode === 'multi') return rows.map((r, i) => ({ id: r.id, parent: 0, depth: 1, index: i, siblings: rows.length }));
  const root = rows[0].id;
  const parentOf = (r: TreeRow) => (r.id === root ? 0 : r.parent === 0 ? root : r.parent);
  const depth = new Map<number, number>([[root, 1]]);
  for (const r of rows.slice(1)) depth.set(r.id, (depth.get(parentOf(r)) ?? 1) + 1);
  const sibs = new Map<number, number[]>();
  for (const r of rows) sibs.set(parentOf(r), [...(sibs.get(parentOf(r)) ?? []), r.id]);
  return rows.map((r) => {
    const list = sibs.get(parentOf(r))!;
    return { id: r.id, parent: parentOf(r), depth: depth.get(r.id)!, index: list.indexOf(r.id), siblings: list.length };
  });
}

/** The server and every server below it, in list order. */
export function subtreeOf(rows: TreeRow[], id: number, mode: SourceMode): number[] {
  if (!rows.some((r) => r.id === id)) return [];
  if (mode === 'multi') return [id];
  if (rows[0].id === id) return rows.map((r) => r.id);
  const inside = new Set([id]);
  for (let grew = true; grew;) {
    grew = false;
    for (const r of rows) if (!inside.has(r.id) && inside.has(r.parent)) { inside.add(r.id); grew = true; }
  }
  return rows.map((r) => r.id).filter((x) => inside.has(x));
}

/** The levels a server takes with everything below it (a server with nothing below: 1). */
export function heightOf(rows: TreeRow[], id: number, mode: SourceMode): number {
  if (mode === 'multi') return 1;
  const root = rows[0]?.id;
  const kids = rows.filter((r) => r.id !== root && (id === root ? r.parent === 0 : r.parent === id));
  return 1 + Math.max(0, ...kids.map((k) => heightOf(rows, k.id, mode)));
}

/** The level of a server in single mode: the source server 1, a server without a pin 2. */
export function depthOf(rows: TreeRow[], id: number): number {
  if (rows[0]?.id === id) return 1;
  const r = rows.find((x) => x.id === id);
  if (!r) return 0;
  return r.parent === 0 ? 2 : 1 + depthOf(rows, r.parent);
}

/** Whether a server may hang under another one (single mode): not under itself or a server below it, and
 *  not deeper than 4 levels with everything below it. */
export function canNest(rows: TreeRow[], id: number, under: number, mode: SourceMode): boolean {
  if (mode === 'multi' || id === under || !rows.some((r) => r.id === under) || !rows.some((r) => r.id === id)) return false;
  if (subtreeOf(rows, id, mode).includes(under)) return false;
  return depthOf(rows, under) + heightOf(rows, id, mode) <= MAX_DEPTH;
}

/** A ticked server joins at the end: it pulls from the source server (or is one more source server). */
export function addServer<T extends TreeRow>(rows: T[], row: T, mode: SourceMode): T[] {
  if (rows.some((r) => r.id === row.id)) return rows;
  return normaliseTree([...rows, { ...row, parent: 0 }], mode);
}

/** A server unticked: the servers that pulled from it pull from its parent. Without the source server the
 *  next one in the list takes its place. */
export function removeServer<T extends TreeRow>(rows: T[], id: number, mode: SourceMode): T[] {
  const gone = rows.find((r) => r.id === id);
  if (!gone) return rows;
  return normaliseTree(rows.filter((r) => r.id !== id).map((r) => (r.parent === id ? { ...r, parent: gone.parent } : r)), mode);
}

/** Moves a server with everything below it: before or after another server (beside it), or inside it as its
 *  last server. Before the source server (single mode) it becomes the source server, and the old one is the
 *  first server below it. The source server itself is not dragged: another server goes before it. An
 *  impossible move returns the list unchanged. */
export function moveServer<T extends TreeRow>(rows: T[], id: number, target: number, place: DropPlace, mode: SourceMode): T[] {
  if (id === target || !rows.some((r) => r.id === id) || !rows.some((r) => r.id === target)) return rows;
  if (mode === 'multi') {
    if (place === 'inside') return rows;
    const moving = rows.find((r) => r.id === id)!;
    const rest = rows.filter((r) => r.id !== id);
    const at = rest.findIndex((r) => r.id === target) + (place === 'after' ? 1 : 0);
    return [...rest.slice(0, at), moving, ...rest.slice(at)];
  }
  const block = subtreeOf(rows, id, mode);
  if (block.includes(target)) return rows; // the source server, or into its own servers
  const root = rows[0].id;
  const moving = rows.filter((r) => block.includes(r.id));
  const rest = rows.filter((r) => !block.includes(r.id));
  if (target === root && place === 'before') {
    const below = moving.slice(1).map((r) => (r.parent === id ? { ...r, parent: 0 } : r));
    return normaliseTree([{ ...moving[0], parent: 0 }, ...rest, ...below], mode);
  }
  let parent: number;
  let at: number;
  if (place === 'inside') {
    if (!canNest(rows, id, target, mode)) return rows;
    parent = target === root ? 0 : target;
    at = rest.findIndex((r) => r.id === target) + (target === root ? rest.length : subtreeOf(rest, target, mode).length);
  } else {
    parent = target === root ? 0 : rest.find((r) => r.id === target)!.parent;
    if ((parent === 0 ? 1 : depthOf(rows, parent)) + heightOf(rows, id, mode) > MAX_DEPTH) return rows;
    const tIdx = rest.findIndex((r) => r.id === target);
    at = target === root ? 1 : place === 'after' ? tIdx + subtreeOf(rest, target, mode).length : tIdx;
  }
  return normaliseTree([...rest.slice(0, at), { ...moving[0], parent }, ...moving.slice(1), ...rest.slice(at)], mode);
}

const siblingsOf = (rows: TreeRow[], n: TreeNode, mode: SourceMode) =>
  flattenTree(rows, mode).filter((x) => x.parent === n.parent && x.depth === n.depth).map((x) => x.id);

/** Up or down among its siblings. The first server below the source server moves up into its place; the
 *  source server moves down by letting the first server below it take its place. */
export function stepServer<T extends TreeRow>(rows: T[], id: number, d: -1 | 1, mode: SourceMode): T[] {
  const n = flattenTree(rows, mode).find((x) => x.id === id);
  if (!n) return rows;
  if (mode === 'multi') {
    const j = n.index + d;
    if (j < 0 || j >= rows.length) return rows;
    const out = [...rows];
    [out[n.index], out[j]] = [out[j], out[n.index]];
    return out;
  }
  const root = rows[0].id;
  if (n.depth === 1) return d === 1 && rows.length > 1 ? moveServer(rows, rows[1].id, root, 'before', mode) : rows;
  if (n.depth === 2 && n.index === 0 && d === -1) return moveServer(rows, id, root, 'before', mode);
  const other = siblingsOf(rows, n, mode)[n.index + d];
  return other === undefined ? rows : moveServer(rows, id, other, d === -1 ? 'before' : 'after', mode);
}

/** Under the server above it at its level, as that server's last one. */
export function indentServer<T extends TreeRow>(rows: T[], id: number, mode: SourceMode): T[] {
  const n = flattenTree(rows, mode).find((x) => x.id === id);
  if (!n || mode === 'multi' || n.depth < 2 || n.index === 0) return rows;
  return moveServer(rows, id, siblingsOf(rows, n, mode)[n.index - 1], 'inside', mode);
}

/** One level up: beside its parent, right after it. */
export function outdentServer<T extends TreeRow>(rows: T[], id: number, mode: SourceMode): T[] {
  const n = flattenTree(rows, mode).find((x) => x.id === id);
  if (!n || mode === 'multi' || n.depth < 3) return rows;
  return moveServer(rows, id, n.parent, 'after', mode);
}

/** What the move buttons of a line can do. */
export function lineMoves(rows: TreeRow[], id: number, mode: SourceMode) {
  const n = flattenTree(rows, mode).find((x) => x.id === id);
  if (!n) return { up: false, down: false, indent: false, outdent: false };
  if (mode === 'multi') return { up: n.index > 0, down: n.index < n.siblings - 1, indent: false, outdent: false };
  const prev = n.depth >= 2 && n.index > 0 ? siblingsOf(rows, n, mode)[n.index - 1] : undefined;
  return {
    up: n.depth === 2 || (n.depth > 2 && n.index > 0),
    down: n.depth === 1 ? rows.length > 1 : n.index < n.siblings - 1,
    indent: prev !== undefined && canNest(rows, id, prev, mode),
    outdent: n.depth >= 3,
  };
}

/** The plan in force of a channel as the engine reports it (GET /api/admin/engine/channels/{id}): who reads the
 *  source and who pulls from whom (#188). */
export interface PlanInForce {
  source: number; parents: Record<string, number>; levels: Record<string, number>; fallback?: number[] | null;
}
/** A server in a channel's plan in force: it reads the source (`source`; every server in multi mode), pulls from
 *  `parent` (`relay`), or reads the source because its parent cannot be reached (`fallback`). */
export interface PlanRow { id: number; role: 'source' | 'relay' | 'fallback'; parent: number; depth: number }

/** The plan in force as rows, the tree read top to bottom: each server under the one it pulls from, readers of the
 *  source first, the fallback readers last; siblings by id. */
export function planRows(p: PlanInForce): PlanRow[] {
  const parents = new Map(Object.entries(p.parents).map(([k, v]) => [Number(k), v]));
  const kids = new Map<number, number[]>();
  for (const [id, par] of parents) {
    if (par === 0) continue;
    kids.set(par, [...(kids.get(par) ?? []), id]);
  }
  const out: PlanRow[] = [];
  const seen = new Set<number>();
  const walk = (id: number, depth: number) => {
    if (seen.has(id)) return;
    seen.add(id);
    const par = parents.get(id) ?? 0;
    out.push({ id, role: par === 0 ? 'source' : 'relay', parent: par, depth });
    for (const k of (kids.get(id) ?? []).sort((a, b) => a - b)) walk(k, depth + 1);
  };
  const roots = [...parents].filter(([, par]) => par === 0).map(([id]) => id)
    .sort((a, b) => (a === p.source ? -1 : b === p.source ? 1 : a - b));
  for (const r of roots) walk(r, 1);
  for (const id of [...parents.keys()].sort((a, b) => a - b)) walk(id, 1); // a parent outside the plan: shown at the top
  for (const id of [...(p.fallback ?? [])].sort((a, b) => a - b)) {
    if (!seen.has(id)) { seen.add(id); out.push({ id, role: 'fallback', parent: 0, depth: 1 }); }
  }
  return out;
}
